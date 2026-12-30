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

	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// An album is removed as one message. The collector notes every item of an album in one Redis hash
// per (chat, media group): message ID to sender ID. A site that decides to delete an item condemns
// the album (a mark in the same hash, set by the same kind of script, so an item is either in the
// list the condemner reads or sees the mark) and deletes every known item. An item that arrives
// afterwards is deleted by the collector when it comes from the sender of the listed items. The
// collector never condemns, so the albums of admins, approved members and channels go only when a
// site decided to delete one of their items. Without Redis, or on a Redis error, a site deletes the
// one message it judged, as before.

const (
	// modAlbumTTL is how long an album's items and its mark are remembered.
	modAlbumTTL = 10 * time.Minute
	// modAlbumReportTTL is how long a reported album is remembered, for the report card's Delete.
	modAlbumReportTTL = modStateTTL
	// modDeleteBatch is the most message IDs one deleteMessages call takes.
	modDeleteBatch = 100

	// The hash fields that are not message IDs: the condemned mark and the delete record claim.
	modAlbumMarkField   = "!"
	modAlbumRecordField = "r"
)

// The answers of modAlbumAddScript.
const (
	modAlbumOpen   = iota // noted, or nothing to do
	modAlbumLate          // the album is condemned and this item is new: delete it
	modAlbumListed        // the album is condemned and the condemner already listed this item
)

func modAlbumKey(chatID int64, group string) string {
	return "xenobot:mod:album:{" + strconv.FormatInt(chatID, 10) + "}:" + group
}

// modAlbumOfKey names the album of one message, for the sites that have only its ID.
func modAlbumOfKey(chatID, msgID int64) string {
	return "xenobot:mod:albumof:{" + strconv.FormatInt(chatID, 10) + "}:" + strconv.FormatInt(msgID, 10)
}

// modAlbumAddScript notes one item. KEYS: 1 album hash, 2 the item's album-of key. ARGV: 1 message
// ID, 2 sender ID, 3 TTL (ms), 4 media group ID. A condemned album takes only items of a sender it
// already lists.
var modAlbumAddScript = redis.NewScript(`
local state = 0
if redis.call('HEXISTS', KEYS[1], '!') == 1 then
  local fields = redis.call('HGETALL', KEYS[1])
  local same = false
  for i = 1, #fields, 2 do
    if fields[i] ~= '!' and fields[i] ~= 'r' and fields[i + 1] == ARGV[2] then same = true end
  end
  if not same then return 0 end
  if redis.call('HEXISTS', KEYS[1], ARGV[1]) == 1 then state = 2 else state = 1 end
end
redis.call('HSET', KEYS[1], ARGV[1], ARGV[2])
redis.call('PEXPIRE', KEYS[1], ARGV[3])
redis.call('SET', KEYS[2], ARGV[4], 'PX', ARGV[3])
return state
`)

// modAlbumCondemnScript marks the album and returns {1 when this call set the mark, the IDs...}.
var modAlbumCondemnScript = redis.NewScript(`
local out = {redis.call('HSETNX', KEYS[1], '!', 1)}
for _, field in ipairs(redis.call('HKEYS', KEYS[1])) do
  if field ~= '!' and field ~= 'r' then out[#out + 1] = tonumber(field) end
end
redis.call('PEXPIRE', KEYS[1], ARGV[1])
return out
`)

// modAlbumDo runs one command on remembered messages or albums under the Redis timeout; a failure is logged by chat ID and class.
func modAlbumDo(chatID int64, run func(ctx context.Context, client *redis.Client) error) bool {
	client := modRedisClient()
	if client == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), raidRedisTimeout)
	defer cancel()
	if err := run(ctx, client); err != nil {
		log.WithField("chat_id", chatID).Debugf("[Moderation] the remembered messages failed: %s", chatRedisErrClass(err))
		return false
	}
	return true
}

// modAlbumAdd notes one item of an album and says what became of it.
func modAlbumAdd(chatID int64, group string, msgID, senderID int64) (state int, ok bool) {
	ok = modAlbumDo(chatID, func(ctx context.Context, client *redis.Client) (err error) {
		state, err = modAlbumAddScript.Run(ctx, client,
			[]string{modAlbumKey(chatID, group), modAlbumOfKey(chatID, msgID)},
			msgID, senderID, modAlbumTTL.Milliseconds(), group).Int()
		return err
	})
	return state, ok
}

// modAlbumCondemn marks the album as removed and returns the IDs of its known items. first says this
// call set the mark. Without Redis or on a Redis error it returns nothing.
func modAlbumCondemn(chatID int64, group string) (ids []int64, first bool) {
	modAlbumDo(chatID, func(ctx context.Context, client *redis.Client) error {
		out, err := modAlbumCondemnScript.Run(ctx, client,
			[]string{modAlbumKey(chatID, group)}, modAlbumTTL.Milliseconds()).Int64Slice()
		if err == nil && len(out) > 0 {
			first, ids = out[0] == 1, out[1:]
		}
		return err
	})
	return ids, first
}

// modAlbumOf returns the media group of a message the collector noted, "" when unknown.
func modAlbumOf(chatID, msgID int64) (group string) {
	modAlbumDo(chatID, func(ctx context.Context, client *redis.Client) error {
		value, err := client.Get(ctx, modAlbumOfKey(chatID, msgID)).Result()
		if err == redis.Nil {
			return nil
		}
		group = value
		return err
	})
	return group
}

// modAlbumKeep keeps a reported message's album long enough for the report card's Delete.
func modAlbumKeep(msg *gotgbot.Message) {
	if msg.MediaGroupId != "" {
		modAlbumKeepItem(msg.Chat.Id, msg.MessageId, msg.MediaGroupId)
	}
}

// modAlbumKeepItem is modAlbumKeep for a caller that has only the IDs.
func modAlbumKeepItem(chatID, msgID int64, group string) {
	modAlbumDo(chatID, func(ctx context.Context, client *redis.Client) error {
		_, err := client.Pipelined(ctx, func(pipe redis.Pipeliner) error {
			pipe.PExpire(ctx, modAlbumKey(chatID, group), modAlbumReportTTL)
			pipe.PExpire(ctx, modAlbumOfKey(chatID, msgID), modAlbumReportTTL)
			return nil
		})
		return err
	})
}

// modAlbumRecordFirst claims the one delete record of an album. Without an answer the caller records.
func modAlbumRecordFirst(chatID int64, group string) bool {
	first := true
	modAlbumDo(chatID, func(ctx context.Context, client *redis.Client) error {
		set, err := client.HSetNX(ctx, modAlbumKey(chatID, group), modAlbumRecordField, 1).Result()
		if err == nil {
			first = set
		}
		return err
	})
	return first
}

// albumTakenKey marks an update whose message, a late album item, the collector already deleted.
const albumTakenKey = "moderationAlbumTaken"

func albumTaken(ctx *ext.Context) bool {
	return ctx != nil && ctx.Data[albumTakenKey] == true
}

// modItem is the message a site decided to delete. senderID is 0 and group "" when unknown. taken says
// the collector deleted it in this update, so no site deletes it, or its album, again.
type modItem struct {
	chatID, msgID, senderID int64
	group                   string
	taken                   bool
	// try, when set, makes a deletion call of this removal, again where that may help (aispamDeletion).
	try func(call func() error) error
}

func modItemOf(msg *gotgbot.Message) modItem {
	it := modItem{chatID: msg.Chat.Id, msgID: msg.MessageId, group: msg.MediaGroupId}
	if sender := msg.GetSender(); sender != nil {
		it.senderID = sender.Id()
	}
	return it
}

// modRemoval is what a removal did. confirmed says Telegram deleted it now, gone that it is not in the
// group any more, whoever deleted it. first says this call may record the deletion: always for a single
// message, once per album for its first confirmed delete. others are the further album items that were
// deleted.
type modRemoval struct {
	confirmed, gone, first bool
	others                 []int64
	err                    error
}

// modSingle deletes one message and says what became of it, like helpers.DeleteMessageReporting.
type modSingle func() (deleted, gone bool, err error)

// modRemove deletes the item, or its whole album with one deleteMessages call per 100 items. single is
// the site's own deletion of the one message: it is used for a message that is no album, without Redis
// or on a Redis error, and when the album call fails. Every message is marked as taken before it is
// deleted, so whoever judges it meanwhile leaves it alone (chatMarkModerated). What is gone no longer
// counts among its sender's last messages.
func modRemove(b *gotgbot.Bot, it modItem, single modSingle) (r modRemoval) {
	defer func() {
		if r.gone {
			lastMessagesDrop(it.chatID, it.senderID, slices.Concat(r.others, []int64{it.msgID})...)
		}
	}()
	alone := func() modRemoval {
		confirmed, gone, err := single()
		return modRemoval{confirmed: confirmed, gone: gone, first: true, err: err}
	}
	chatMarkModerated(it.chatID, it.msgID)
	if it.taken {
		return modRemoval{confirmed: true, gone: true, first: modAlbumRecordFirst(it.chatID, it.group)}
	}
	if it.group == "" {
		return alone()
	}
	if it.senderID != 0 {
		// The item itself, for a site that runs before the collector: later items are matched by sender.
		modAlbumAdd(it.chatID, it.group, it.msgID, it.senderID)
	}
	ids, _ := modAlbumCondemn(it.chatID, it.group)
	if len(ids) == 0 {
		return alone()
	}
	others := slices.DeleteFunc(slices.Clone(ids), func(id int64) bool { return id == it.msgID })
	ids = append(slices.Clone(others), it.msgID)
	slices.Sort(ids)
	chatMarkModerated(it.chatID, others...)
	for chunk := range slices.Chunk(ids, modDeleteBatch) {
		try := it.try
		if try == nil {
			try = func(call func() error) error { return call() }
		}
		if err := try(func() error { _, err := b.DeleteMessages(it.chatID, chunk, nil); return err }); err != nil {
			log.WithField("chat_id", it.chatID).Warnf("[Moderation] an album could not be deleted: %s", forwardBlockErrClass(err))
			r := alone()
			r.first = r.confirmed && modAlbumRecordFirst(it.chatID, it.group)
			return r
		}
	}
	return modRemoval{confirmed: true, gone: true, first: modAlbumRecordFirst(it.chatID, it.group), others: others}
}

// modAlbumExpand adds the rest of every album the messages belong to, as far as it is still remembered.
func modAlbumExpand(chatID int64, ids []int64) []int64 {
	keys := make([]string, len(ids))
	for i, id := range ids {
		keys[i] = modAlbumOfKey(chatID, id)
	}
	var groups []any
	modAlbumDo(chatID, func(ctx context.Context, client *redis.Client) (err error) {
		groups, err = client.MGet(ctx, keys...).Result()
		return err
	})
	out, seen := slices.Clone(ids), map[any]bool{nil: true}
	for _, group := range groups {
		if name, ok := group.(string); ok && !seen[group] {
			items, _ := modAlbumCondemn(chatID, name)
			out = append(out, items...)
		}
		seen[group] = true
	}
	return out
}

// modDeleteMany deletes messages of one chat, 100 to a call, and one by one where Telegram refuses such a
// call, and marks them as taken first, as modRemove does. deleted are the ones that are gone now, in order;
// Telegram skips, without a word, those gone before. unanswered are the ones a rate limit, a timeout or a
// server error left where they were, or may have: at a rate limit, or once a single deletion fails that way,
// no more requests follow.
func modDeleteMany(b *gotgbot.Bot, chatID int64, ids []int64) (deleted, unanswered []int64) {
	ids = slices.Clone(ids)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	chatMarkModerated(chatID, ids...)
	for start := 0; start < len(ids); start += modDeleteBatch {
		chunk := ids[start:min(start+modDeleteBatch, len(ids))]
		_, err := b.DeleteMessages(chatID, chunk, nil)
		if err == nil {
			deleted = append(deleted, chunk...)
			continue
		}
		log.WithField("chat_id", chatID).Warnf("[Moderation] messages could not be deleted at once: %s", forwardBlockErrClass(err))
		if followupIsTooManyRequests(err) {
			return deleted, ids[start:]
		}
		for i, id := range chunk {
			_, gone, err := helpers.DeleteMessageReporting(b, chatID, id)
			if err != nil && !isTelegramClientError(err) {
				return deleted, ids[start+i:]
			}
			if gone {
				deleted = append(deleted, id)
			}
		}
	}
	return deleted, nil
}

// modDeleteSingle is the one-message deletion most sites use.
func modDeleteSingle(b *gotgbot.Bot, chatID, msgID int64) modSingle {
	return func() (bool, bool, error) { return helpers.DeleteMessageReporting(b, chatID, msgID) }
}

// modDeleteForAdmin deletes one message an admin pointed at; deleted says Telegram did it now. Once it is
// gone the AI keeps nothing of it, and it no longer counts among the last messages of whoever sent it,
// senderID as far as it is known (0 when not).
func modDeleteForAdmin(b *gotgbot.Bot, chatID, senderID, msgID int64) (deleted bool, err error) {
	chatMarkModerated(chatID, msgID)
	deleted, gone, err := helpers.DeleteMessageReporting(b, chatID, msgID)
	if gone {
		modForgetDeleted(chatID, []int64{msgID}, senderID)
	}
	return deleted, err
}

// modRemoveModerated is modRemove for a site that keeps the message it removes out of the
// conversation's stores: the other album items were already logged when they arrived, so they are
// taken out like any late removal (the caller handles the message itself, once it is gone).
func modRemoveModerated(b *gotgbot.Bot, it modItem, single modSingle) modRemoval {
	r := modRemove(b, it, single)
	chatForgetModerated(it.chatID, r.others...)
	first := slices.Min(append(slices.Clone(r.others), it.msgID))
	// A removed message that had counted toward a newcomer's trust gives it back (Phase 54).
	newcomerUnclean(it.chatID, it.senderID, first)
	return r
}

// modDeleteItem deletes a message a moderation rule judged, with its album. first says this call may
// record the deletion (see modRemoval).
func modDeleteItem(b *gotgbot.Bot, ctx *ext.Context, msg *gotgbot.Message) (first bool, err error) {
	r := modDeleteJudged(b, ctx, msg)
	return r.first, r.err
}

// modDeleteJudged is modDeleteItem with all of what became of the message.
func modDeleteJudged(b *gotgbot.Bot, ctx *ext.Context, msg *gotgbot.Message) modRemoval {
	it := modItemOf(msg)
	it.taken = albumTaken(ctx)
	return modRemoveModerated(b, it, modDeleteSingle(b, msg.Chat.Id, msg.MessageId))
}

// albumCollector notes every message of a person (lastMessageNote) and every album item (group
// raidFloodGroup, after the flood watcher), and deletes an item that arrives after its album was
// condemned. It costs one Redis round trip per message and one more per album item. Its result is
// preset to ext.ContinueGroups and the recover comes first, so no path ends the update.
func (moduleStruct) albumCollector(b *gotgbot.Bot, ctx *ext.Context) (result error) {
	result = ext.ContinueGroups
	defer error_handling.RecoverFromPanic("albumCollector", "Moderation")

	msg := ctx.EffectiveMessage
	if msg == nil || !strings.HasSuffix(msg.Chat.Type, "group") {
		return result
	}
	lastMessageNote(b, ctx)
	if msg.MediaGroupId == "" {
		return result
	}
	it := modItemOf(msg)
	if it.senderID == 0 {
		return result
	}
	state, ok := modAlbumAdd(it.chatID, it.group, it.msgID, it.senderID)
	if !ok || state == modAlbumOpen {
		return result
	}
	markUpdateModerated(ctx)
	if state == modAlbumLate {
		_, gone, err := helpers.DeleteMessageReporting(b, it.chatID, it.msgID)
		if err != nil {
			log.WithField("chat_id", it.chatID).Debugf("[Moderation] a late album item could not be deleted: %s", forwardBlockErrClass(err))
		}
		if gone {
			ctx.Data[albumTakenKey] = true // markUpdateModerated made the map
			lastMessagesDrop(it.chatID, it.senderID, it.msgID)
		}
	}
	return result
}
