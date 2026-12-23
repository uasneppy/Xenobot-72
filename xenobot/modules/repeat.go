package modules

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/newcomers"
	"github.com/uasneppy/Xenobot-72/xenobot/db/spammarks"
	"github.com/uasneppy/Xenobot-72/xenobot/db/staff"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/extraction"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// The same message posted again and again (Phase 54). Copies are recognised by the Phase 53
// fingerprint and remembered in Redis for repeatWindow: the third by one member, or a third member
// posting it, removes them all, and later copies go at once. Without Redis the rule does nothing.

const (
	repeatWindow = 10 * time.Minute
	// repeatCopies by one member, or as many members, set the rule off.
	repeatCopies     = 3
	repeatMuteSecs   = 60 * 60
	repeatAlertEvery = time.Hour
	// repeatAlertGroups is how many linked groups one member's copies reach before the staff hear.
	repeatAlertGroups = 3
)

// Variables only so a test can move the clock, shrink the list and the post's time, or fail the mark.
var (
	repeatTime        = time.Now
	repeatMarkRead    = spammarks.Get
	repeatCap         = 2000
	repeatPostTimeout = 10 * time.Second
)

// The states repeatAddScript answers for a counted copy; a known one (a redelivery or a further
// album item) answers {'0'} alone.
const (
	repeatOpen = "1" // the rule is off, or the text is spared for the rest of the window
	repeatNow  = "2" // this copy set the rule off
	repeatLate = "3" // the rule was already off
)

// repeatAddScript notes one copy of a text in a group. KEYS: 1 the text's hash, 2 its items by time.
// ARGV: 1 item, 2 message ID, 3 sender ID, 4 now (s), 5 window (s), 6 the most copies kept. The hash
// holds "c:<item>" ("message sender", the message negative when the newcomer rule removed it), "n:<sender>" (the sender's copies), "people", "!" (when the
// rule went off), "g" (when an admin's mark spared the text), "u:<id>" (a member recorded) and
// "x:<id>" (one muted). Copies older than the window, and the oldest over the cap, are dropped with
// their counts, so one call costs what it drops and not the length of the list; only the copy that
// sets the rule off reads it all. It answers the state, the sender's copies, the members who posted
// and, for that copy, every copy as field, value pairs.
var repeatAddScript = redis.NewScript(`
local now, window, cap = tonumber(ARGV[4]), tonumber(ARGV[5]), tonumber(ARGV[6])
local function forget(item)
  redis.call('ZREM', KEYS[2], item)
  local value = redis.call('HGET', KEYS[1], 'c:' .. item)
  if not value then return end
  redis.call('HDEL', KEYS[1], 'c:' .. item)
  local sender = string.match(value, '%d+$')
  if redis.call('HINCRBY', KEYS[1], 'n:' .. sender, -1) <= 0 then
    redis.call('HDEL', KEYS[1], 'n:' .. sender)
    redis.call('HINCRBY', KEYS[1], 'people', -1)
  end
end
for _, item in ipairs(redis.call('ZRANGEBYSCORE', KEYS[2], '-inf', now - window)) do forget(item) end
for _, mark in ipairs({'!', 'g'}) do
  local at = redis.call('HGET', KEYS[1], mark)
  if at and tonumber(at) <= now - window then redis.call('HDEL', KEYS[1], mark) end
end
if redis.call('ZSCORE', KEYS[2], ARGV[1]) then return {'0'} end
local over = redis.call('ZCARD', KEYS[2]) - cap + 1
if over > 0 then
  for _, item in ipairs(redis.call('ZRANGE', KEYS[2], 0, over - 1)) do forget(item) end
end
redis.call('ZADD', KEYS[2], now, ARGV[1])
redis.call('HSET', KEYS[1], 'c:' .. ARGV[1], ARGV[2] .. ' ' .. ARGV[3])
local mine = redis.call('HINCRBY', KEYS[1], 'n:' .. ARGV[3], 1)
if mine == 1 then redis.call('HINCRBY', KEYS[1], 'people', 1) end
local people = tonumber(redis.call('HGET', KEYS[1], 'people'))
redis.call('EXPIRE', KEYS[1], window)
redis.call('EXPIRE', KEYS[2], window)
local state, out = '1', {}
if redis.call('HEXISTS', KEYS[1], '!') == 1 then
  state = '3'
elseif redis.call('HEXISTS', KEYS[1], 'g') == 0 and (mine >= 3 or people >= 3) then
  state = '2'
  local all = redis.call('HGETALL', KEYS[1])
  for i = 1, #all, 2 do
    local kind = string.sub(all[i], 1, 2)
    if kind == 'c:' then
      out[#out + 1] = all[i]
      out[#out + 1] = all[i + 1]
    elseif kind == 'u:' or kind == 'x:' then
      redis.call('HDEL', KEYS[1], all[i])
    end
  end
  redis.call('HSET', KEYS[1], '!', now)
end
table.insert(out, 1, tostring(people))
table.insert(out, 1, tostring(mine))
table.insert(out, 1, state)
return out
`)

// repeatCopy is one counted post of a text: a message, or a whole album.
type repeatCopy struct {
	item          string
	msgID, sender int64
	// taken says the newcomer rule removed this copy: it counts, and is that rule's to delete,
	// record and announce.
	taken bool
}

// repeatCase is one copy that was just counted, with the other copies of its text.
type repeatCase struct {
	b           *gotgbot.Bot
	ctx         *ext.Context
	msg         *gotgbot.Message
	client      *redis.Client
	settings    newcomers.Settings
	key         string
	fingerprint string
	state       string
	// own counts the sender's copies and people the members who posted the text; copies holds
	// every copy when this one set the rule off.
	own, people int
	copies      []repeatCopy
	mine        repeatCopy
}

// repeatWatcher runs after the newcomer rules, in their group, on new messages only. It never ends
// an update.
func (moduleStruct) repeatWatcher(b *gotgbot.Bot, ctx *ext.Context) (result error) {
	result = ext.ContinueGroups
	defer error_handling.RecoverFromPanic("repeatWatcher", "Repeats")

	r := repeatCount(b, ctx)
	if r == nil {
		return result
	}
	if r.state != repeatOpen {
		r.act()
	}
	// The staff hear after the copies are gone: a slow post never delays the removal.
	r.alertStaff()
	return result
}

// repeatCount counts the update's message as a copy of its text, nil when there is nothing to do.
// With the rule off it reads the settings and nothing else.
func repeatCount(b *gotgbot.Bot, ctx *ext.Context) *repeatCase {
	msg := ctx.Message
	if msg == nil || (msg.Chat.Type != "group" && msg.Chat.Type != "supergroup") {
		return nil
	}
	settings := newcomerSettingsOf(ctx, msg.Chat.Id)
	if settings.RepeatAction == newcomers.RepeatOff {
		return nil
	}
	// A message another rule removed, or the forward blocklist acted on, is theirs alone. The newcomer
	// rule's still counts: with both on, a wave of advertisements would otherwise never be seen.
	taken, newcomer := ctx.Data[newcomerTookKey].(bool)
	if acted, _ := ctx.Data[updateUncleanKey].(bool); !newcomer && (acted || updateRemovedByModeration(ctx)) {
		return nil
	}
	if _, slash, ok := raidFloodItemKey(msg); !ok || slash {
		return nil
	}
	userID, ok := raidFloodSenderCounts(b, ctx)
	if !ok || ctx.EffectiveSender.User.IsBot {
		return nil
	}
	if !repeatComparable(msg) {
		return nil
	}
	fingerprint := spamFingerprint(moderationViewOf(msg))
	client := modRedisClient()
	if fingerprint == "" || client == nil || presenceIsStaffGroupMemo(ctx, msg.Chat.Id) ||
		memberDeletionExempt(b, msg.Chat.Id, userID) {
		return nil
	}

	r := &repeatCase{
		b: b, ctx: ctx, msg: msg, client: client, settings: settings, fingerprint: fingerprint,
		key:  "xenobot:mod:rep:{" + strconv.FormatInt(msg.Chat.Id, 10) + "}:" + fingerprint,
		mine: repeatCopy{item: raidAIItemKey(msg), msgID: msg.MessageId, sender: userID, taken: taken},
	}
	stored := msg.MessageId
	if taken {
		stored = -stored
	}
	redisCtx, cancel := context.WithTimeout(context.Background(), raidRedisTimeout)
	defer cancel()
	out, err := repeatAddScript.Run(redisCtx, client, []string{r.key, r.key + ":at"},
		r.mine.item, stored, userID, repeatTime().Unix(), int64(repeatWindow/time.Second), repeatCap).StringSlice()
	if err != nil {
		newcomerWarnf(msg.Chat.Id, "a copy could not be counted", err)
		return nil
	}
	if len(out) < 3 {
		return nil // already counted
	}
	r.read(out)
	return r
}

// repeatComparable reports whether the words of a message tell it from others. The title of a shared
// story, and the buttons under media with no words of its own, are the same for every post of one
// channel, so different posts would count as copies.
func repeatComparable(msg *gotgbot.Message) bool {
	if msg.Story != nil {
		return false
	}
	return msg.Poll != nil || msg.RichMessage != nil || msg.Quote != nil || buildModerationMatchText(msg) != "" ||
		!newcomerHasMedia(msg)
}

// read takes the script's answer: the state, the member's own copies, the people, then each copy.
func (r *repeatCase) read(out []string) {
	r.state = out[0]
	r.own, _ = strconv.Atoi(out[1])
	r.people, _ = strconv.Atoi(out[2])
	for i := 3; i+1 < len(out); i += 2 {
		parts := strings.Fields(out[i+1])
		if len(parts) != 2 {
			continue
		}
		msgID, _ := strconv.ParseInt(parts[0], 10, 64)
		sender, _ := strconv.ParseInt(parts[1], 10, 64)
		r.copies = append(r.copies, repeatCopy{
			item: strings.TrimPrefix(out[i], "c:"), msgID: max(msgID, -msgID), sender: sender, taken: msgID < 0,
		})
	}
}

// hashDo runs one command on the text's hash and reports whether Redis answered.
func (r *repeatCase) hashDo(run func(ctx context.Context) error) bool {
	ctx, cancel := context.WithTimeout(context.Background(), raidRedisTimeout)
	defer cancel()
	if err := run(ctx); err != nil {
		newcomerWarnf(r.msg.Chat.Id, "the copies could not be updated", err)
		return false
	}
	return true
}

// once claims a mark of the text's hash, so a member is recorded and muted once per trigger.
func (r *repeatCase) once(field string) (won bool) {
	r.hashDo(func(ctx context.Context) (err error) {
		won, err = r.client.HSetNX(ctx, r.key, field, repeatTime().Unix()).Result()
		return err
	})
	return won
}

func (r *repeatCase) drop(field string) {
	r.hashDo(func(ctx context.Context) error { return r.client.HDel(ctx, r.key, field).Err() })
}

// mark reads the group's mark on the text: good says an admin called it not spam, ok that the mark
// could be read.
func (r *repeatCase) mark() (good, ok bool) {
	ctx, cancel := context.WithTimeout(context.Background(), raidSettingsTimeout)
	defer cancel()
	verdict, err := repeatMarkRead(ctx, r.msg.Chat.Id, r.fingerprint)
	if err != nil {
		newcomerWarnf(r.msg.Chat.Id, "a text's mark could not be read", err)
		return false, false
	}
	return verdict == spammarks.VerdictGood, true
}

// allowed reports whether the rule may act on the text. One marked as not spam is spared for the
// rest of the window without being asked again; after a failed read the next copy asks again.
func (r *repeatCase) allowed() bool {
	good, ok := r.mark()
	if ok && !good {
		return true
	}
	r.drop("!")
	if good {
		r.hashDo(func(ctx context.Context) error {
			return r.client.HSet(ctx, r.key, "g", repeatTime().Unix()).Err()
		})
	}
	return false
}

// repeatPerson is what became of one member's copies.
type repeatPerson struct {
	removed int
	// first is the oldest message this rule removes, last the newest the member posted.
	first, last int64
	item        string
	mute, isNew bool
}

// act removes the copies and, when the group asks, mutes: on the trigger every known copy, later
// only this one.
func (r *repeatCase) act() {
	if !r.allowed() {
		return
	}
	chat := &r.msg.Chat
	// own counts each member's copies: repeatCopies of them make a repeater, however many posted.
	own := map[int64]int{r.mine.sender: r.own}
	if r.state == repeatNow {
		clear(own)
		for _, c := range r.copies {
			own[c.sender]++
		}
	}
	targets := []repeatCopy{r.mine}
	if r.state == repeatNow {
		targets = r.copies
	}
	targets, people := r.gather(targets)
	// Who is still new is read before the removal takes their count back.
	if r.settings.RepeatAction == newcomers.RepeatDeleteMute {
		ctx, cancel := context.WithTimeout(context.Background(), newcomerTimeout)
		defer cancel()
		for id, p := range people {
			if r.people >= repeatCopies && own[id] < repeatCopies {
				p.isNew, _ = newcomerState(ctx, chat.Id, id)
			}
			p.mute = own[id] >= repeatCopies || p.isNew
		}
	}
	// What the newcomer rule removed is not deleted, recorded or announced again.
	mineReported := r.remove(slices.DeleteFunc(targets, func(c repeatCopy) bool { return c.taken }), people)

	removed := 0
	for id, p := range people {
		removed += p.removed
		r.punish(id, p)
	}
	if r.state == repeatNow && removed > 0 && (mineReported || r.mine.taken) {
		r.notice(own[r.mine.sender] >= repeatCopies)
	}
}

// gather sorts the copies by member and leaves out those of members the rule spares.
func (r *repeatCase) gather(targets []repeatCopy) (kept []repeatCopy, people map[int64]*repeatPerson) {
	people = map[int64]*repeatPerson{}
	var spared []int64
	kept = slices.DeleteFunc(slices.Clone(targets), func(c repeatCopy) bool {
		if slices.Contains(spared, c.sender) {
			return true
		}
		p := people[c.sender]
		if p == nil {
			// Someone approved or promoted since their copy was counted is left alone.
			if c.sender != r.mine.sender && memberDeletionExempt(r.b, r.msg.Chat.Id, c.sender) {
				spared = append(spared, c.sender)
				return true
			}
			p = &repeatPerson{}
			people[c.sender] = p
		}
		if !c.taken && (p.first == 0 || c.msgID < p.first) {
			p.first = c.msgID
		}
		if c.msgID >= p.last {
			p.last, p.item = c.msgID, c.item
		}
		return false
	})
	return kept, people
}

// remove deletes the copies, albums whole, in one call, and counts for each member those this rule
// is the one to report. It reports whether the update's own message is one of them.
func (r *repeatCase) remove(targets []repeatCopy, people map[int64]*repeatPerson) (mine bool) {
	if len(targets) == 0 {
		return false
	}
	chat := &r.msg.Chat
	if !chat_status.CanBotDelete(r.b, r.ctx, chat) {
		markUpdateUnclean(r.ctx)
		return false
	}
	markUpdateModerated(r.ctx)
	// Claimed before the delete: an AI check that then finds a message gone knows who took it.
	won := make([]bool, len(targets))
	for i, c := range targets {
		won[i] = modReportClaim(chat.Id, c.item, modClaimRepeat)
	}
	idsOf := make([][]int64, len(targets))
	var ids []int64
	for i, c := range targets {
		idsOf[i] = []int64{c.msgID}
		if group, album := strings.CutPrefix(c.item, "g:"); album {
			if c.msgID == r.msg.MessageId {
				modAlbumAdd(chat.Id, group, c.msgID, c.sender)
			}
			items, _ := modAlbumCondemn(chat.Id, group)
			idsOf[i] = append(idsOf[i], items...)
		}
		ids = append(ids, idsOf[i]...)
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	for _, id := range ids {
		chatMarkModerated(chat.Id, id)
	}
	deleted := map[int64]bool{}
	for chunk := range slices.Chunk(ids, modDeleteBatch) {
		if _, err := r.b.DeleteMessages(chat.Id, chunk, nil); err == nil {
			for _, id := range chunk {
				deleted[id] = true
			}
			continue
		} else {
			log.WithField("chat_id", chat.Id).Warnf("[Repeats] the copies could not be deleted at once: %s", forwardBlockErrClass(err))
		}
		for _, id := range chunk {
			deleted[id], _ = helpers.DeleteMessageReporting(r.b, chat.Id, id)
		}
	}
	for _, id := range ids {
		// The log watcher skips this update's own message; the earlier ones are in it already.
		if deleted[id] && id != r.msg.MessageId {
			chatForgetModerated(chat.Id, id)
		}
	}
	for i, c := range targets {
		if !slices.ContainsFunc(idsOf[i], func(id int64) bool { return deleted[id] }) {
			if won[i] {
				modReportDrop(chat.Id, c.item)
			}
			continue
		}
		if !won[i] {
			continue
		}
		people[c.sender].removed++
		mine = mine || c.item == r.mine.item
	}
	return mine
}

// repeatMayMute reads the member live before a mute, which would replace whatever holds them now:
// only a member of the group with all the group gives everyone is muted. Someone who left, an
// administrator, anyone already restricted and an answer that cannot be read are left alone.
func repeatMayMute(b *gotgbot.Bot, chatID, userID int64) bool {
	ctx, cancel := context.WithTimeout(context.Background(), memberDeletionAdminTimeout)
	defer cancel()
	live, err := memberDeletionLiveMember(ctx, b, chatID, userID)
	if err != nil {
		newcomerWarnf(chatID, "a member to mute could not be read", err)
		return false
	}
	switch live.Status {
	case gotgbot.ChatMemberStatusMember:
		return true
	case gotgbot.ChatMemberStatusRestricted:
		if !live.IsMember || !live.CanSendMessages {
			return false
		}
		defaults, _, err := memberReqUnmutePermissions(ctx, b, chatID)
		if err != nil {
			newcomerWarnf(chatID, "the group's permissions could not be read", err)
			return false
		}
		return !memberReqRestrictedBelow(live, defaults) && !repeatRestrictedExtras(live, defaults)
	}
	return false
}

// repeatRestrictedExtras covers the rights memberReqRestrictedBelow leaves out: reactions, tag
// editing and topics. One the group's defaults do not state is Telegram's to derive.
func repeatRestrictedExtras(live gotgbot.MergedChatMember, defaults gotgbot.ChatPermissions) bool {
	taken := func(given *bool, has bool) bool { return given != nil && *given && !has }
	return taken(defaults.CanReactToMessages, live.CanReactToMessages) ||
		taken(defaults.CanEditTag, live.CanEditTag) ||
		taken(defaults.CanManageTopics, live.CanManageTopics)
}

// punish mutes the member when their copies call for it, takes back the trust those copies earned,
// and records what was done, one row per member and trigger.
func (r *repeatCase) punish(userID int64, p *repeatPerson) {
	chat := &r.msg.Chat
	muteField := "x:" + strconv.FormatInt(userID, 10)
	var until int64
	if p.mute && chat_status.CanBotRestrict(r.b, r.ctx, chat) && repeatMayMute(r.b, chat.Id, userID) && r.once(muteField) {
		won, release := modClaimPunish(chat.Id, p.item, false)
		if won {
			var err error
			until, err = applyTimedPunishment(r.b, chat.Id, userID, "tmute", repeatMuteSecs)
			if err != nil {
				log.WithFields(log.Fields{"chat_id": chat.Id, "user_id": userID}).
					Warnf("[Repeats] the mute failed: %s", forwardBlockErrClass(err))
				if modRefused(err) {
					release()
				}
			}
		}
		if until == 0 {
			r.drop(muteField)
		}
	}
	if p.removed > 0 {
		newcomerUnclean(chat.Id, userID, p.first)
	}
	// The record mark is taken only when there is something to record.
	if until == 0 && p.removed == 0 {
		return
	}
	if first := r.once("u:" + strconv.FormatInt(userID, 10)); until == 0 && !first {
		return
	}
	var name string
	if userID == r.mine.sender {
		name = r.ctx.EffectiveSender.User.FirstName
	} else {
		_, name, _ = extraction.GetUserInfo(userID)
	}
	entry := modEntry{
		Chat: chat, TargetID: userID, TargetName: name, ActorKind: modrecords.ActorRule,
		Action: modrecords.ActionDelete, Source: modrecords.SourceRepeat, MessageID: p.last,
	}
	if p.removed > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), modRecordTimeout)
		entry.Reason, _ = modLogTranslator(ctx, chat.Id).GetString("repeat_reason", map[string]any{"n": p.removed})
		cancel()
	}
	if until > 0 {
		entry.Action, entry.Until = modrecords.ActionMute, until
	}
	recordModeration(r.b, entry)
}

// notice says once per trigger why the copies went. It names the member only when one member
// repeated the message, and shares the newcomer notices' cap.
func (r *repeatCase) notice(one bool) {
	key, params := "repeat_notice_many", map[string]any{}
	var target int64
	if one {
		member := r.ctx.EffectiveSender.User
		key, target = "repeat_notice_one", member.Id
		params["user"] = memberReqMention(*member, strconv.FormatInt(member.Id, 10))
	}
	if !newcomerNoticeAllow(r.msg.Chat.Id, target) {
		return
	}
	newcomerSendNotice(r.b, r.msg, key, params)
}

// repeatStaffScript notes the group a member's copy reached and answers every group inside the
// window. KEYS: 1 the set. ARGV: 1 chat ID, 2 now (s), 3 window (s).
var repeatStaffScript = redis.NewScript(`
redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', tonumber(ARGV[2]) - tonumber(ARGV[3]))
redis.call('ZADD', KEYS[1], ARGV[2], ARGV[1])
redis.call('EXPIRE', KEYS[1], ARGV[3])
return redis.call('ZRANGE', KEYS[1], 0, -1)
`)

// alertStaff tells the Staff Group of a linked chat that one member posted one text in
// repeatAlertGroups of its groups. It shows no text and acts on nothing.
func (r *repeatCase) alertStaff() {
	link := staff.GetLinkOfGroup(r.msg.Chat.Id)
	if link == nil {
		return
	}
	suffix := "{" + strconv.FormatInt(link.StaffChatID, 10) + "}:" +
		strconv.FormatInt(r.mine.sender, 10) + ":" + r.fingerprint
	ctx, cancel := context.WithTimeout(context.Background(), repeatPostTimeout)
	defer cancel()
	chats, err := repeatStaffScript.Run(ctx, r.client, []string{"xenobot:mod:repx:" + suffix},
		r.msg.Chat.Id, repeatTime().Unix(), int64(repeatWindow/time.Second)).StringSlice()
	if err != nil {
		newcomerWarnf(r.msg.Chat.Id, "a copy could not be counted across groups", err)
		return
	}
	if len(chats) < repeatAlertGroups {
		return
	}
	// Only groups that still have the rule on and are still linked to this Staff Group count.
	var titles []string
	for _, field := range chats {
		chatID, _ := strconv.ParseInt(field, 10, 64)
		settings, err := newcomers.Get(ctx, chatID)
		other := staff.GetLinkOfGroup(chatID)
		if err != nil || settings.RepeatAction == newcomers.RepeatOff || other == nil || other.StaffChatID != link.StaffChatID {
			continue
		}
		titles = append(titles, "• "+staffDisplayTitle(other.GroupTitle))
	}
	if len(titles) < repeatAlertGroups {
		return
	}
	latch := "xenobot:mod:repalert:" + suffix
	if told, err := r.client.Exists(ctx, latch).Result(); err != nil || told > 0 {
		return // told this hour: no need to read the mark again
	}
	// A text the group of this copy calls not spam, or may call so, is nobody's business.
	if good, ok := r.mark(); good || !ok {
		return
	}
	if first, err := r.client.SetNX(ctx, latch, 1, repeatAlertEvery).Result(); err != nil || !first {
		return
	}
	member := r.ctx.EffectiveSender.User
	text, _ := staffChatTranslator(link.StaffChatID).GetString("repeat_staff_alert", map[string]any{
		"user": memberReqMention(*member, strconv.FormatInt(member.Id, 10)),
		"id":   strconv.FormatInt(member.Id, 10), "n": len(titles), "groups": strings.Join(titles, "\n"),
	})
	err = lockdownPaced(ctx, func(callCtx context.Context) error {
		_, err := r.b.SendMessageWithContext(callCtx, link.StaffChatID, text, &gotgbot.SendMessageOpts{
			ParseMode:          formatting.HTML,
			LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
		})
		return err
	})
	if err != nil {
		log.WithField("chat_id", link.StaffChatID).Warnf("[Repeats] the staff alert failed: %s", forwardBlockErrClass(err))
		// Nobody was told, so the next copy tries again. The post may have used up its context.
		delCtx, done := context.WithTimeout(context.Background(), raidRedisTimeout)
		defer done()
		r.client.Del(delCtx, latch)
	}
}
