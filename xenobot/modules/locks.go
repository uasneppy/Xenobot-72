package modules

import (
	"context"
	"errors"
	"fmt"
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/message"
	log "github.com/sirupsen/logrus"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters"

	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/locks"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/updatememo"

	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

var (
	locksModule = moduleStruct{
		moduleName:        "Locks",
		permHandlerGroup:  5,
		restrHandlerGroup: 6,
	}
	// rtlMatch is a letter of a right-to-left script, or anything of the Arabic block.
	rtlMatch                 = regexp.MustCompile(`[\x{0600}-\x{06FF}\p{Arabic}\p{Hebrew}\p{Syriac}\p{Thaana}\p{Nko}]`)
	OTHER    filters.Message = func(msg *gotgbot.Message) bool {
		return msg.Game != nil || msg.Sticker != nil || message.Animation(msg)
	}
	MEDIA filters.Message = func(msg *gotgbot.Message) bool {
		return msg.Audio != nil || msg.Document != nil || msg.VideoNote != nil || msg.Video != nil || msg.Voice != nil || msg.Photo != nil ||
			msg.LivePhoto != nil || msg.PaidMedia != nil || msg.Story != nil
	}
	// MESSAGES is anything a member can post; service messages are not.
	MESSAGES filters.Message = func(msg *gotgbot.Message) bool {
		return msg.Text != "" || msg.RichMessage != nil || msg.Checklist != nil || msg.Contact != nil || msg.Location != nil || msg.Venue != nil ||
			msg.Poll != nil || msg.Dice != nil || msg.Giveaway != nil || msg.GiveawayWinners != nil || msg.Invoice != nil || MEDIA(msg) || OTHER(msg)
	}
	// PREVIEW is a link written in the text or caption, the kind that shows a preview.
	PREVIEW filters.Message = func(msg *gotgbot.Message) bool {
		return moderationLinkEntity(msg.Entities) || moderationLinkEntity(msg.CaptionEntities)
	}

	lockMap = map[string]filters.Message{
		"sticker": message.Sticker,
		"audio":   message.Audio,
		"voice":   message.Voice,
		"document": func(msg *gotgbot.Message) bool {
			return msg.Document != nil && msg.Animation == nil
		},
		"video":     message.Video,
		"videonote": message.VideoNote,
		"contact":   message.Contact,
		"photo":     message.Photo,
		"gif":       message.Animation,
		"url":       moderationHasLink,
		"programs":  lockPrograms,
		"bots":      message.NewChatMembers,
		// A shared story is a forward, as in the newcomer rules.
		"forward": func(msg *gotgbot.Message) bool {
			return msg.ForwardOrigin != nil || msg.Story != nil
		},
		"game":     message.Game,
		"location": message.Location,
		"rtl": func(msg *gotgbot.Message) bool {
			return rtlMatch.MatchString(moderationViewOf(msg).MatchText())
		},
		"anonchannel": func(msg *gotgbot.Message) bool {
			return msg.GetSender().IsAnonymousChannel()
		},
	}

	restrMap = map[string]filters.Message{
		"messages": MESSAGES,
		"comments": MESSAGES,
		"media":    MEDIA,
		"other":    OTHER,
		"previews": PREVIEW,
		"all":      message.All,
	}

	cachedLockTypes     []string
	cachedLockTypesOnce sync.Once
)

func (moduleStruct) getLockMapAsArray() []string {
	cachedLockTypesOnce.Do(func() {
		tmpMap := make(map[string]filters.Message, len(lockMap)+len(restrMap))

		for r, rk := range restrMap {
			tmpMap[r] = rk
		}
		for l, lk := range lockMap {
			tmpMap[l] = lk
		}

		lockTypes := make([]string, 0, len(tmpMap))
		for k := range tmpMap {
			lockTypes = append(lockTypes, k)
		}
		slices.Sort(lockTypes)
		cachedLockTypes = lockTypes
	})

	return cachedLockTypes
}

func (moduleStruct) buildLockTypesMessage(chatID int64) (res string) {
	chatLocks := locks.GetChatLocks(chatID)

	newMapLocks := chatLocks
	tr := i18n.MustNewTranslator(lang.GetLanguage(&ext.Context{EffectiveChat: &gotgbot.Chat{Id: chatID}}))
	res, _ = tr.GetString("locks_current_locks_header")

	keys := make([]string, 0, len(newMapLocks))
	for k := range newMapLocks {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var sb strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&sb, "\n - %s = %v", k, newMapLocks[k])
	}
	res += sb.String()

	return
}

func (m moduleStruct) locktypes(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	if chat_status.CheckDisabledCmd(b, msg, "locktypes") {
		return ext.EndGroups
	}
	connectedChat := chat_status.IsUserConnected(b, ctx, false, true)
	if connectedChat == nil {
		return ext.EndGroups
	}
	ctx.EffectiveChat = connectedChat
	_locktypes := m.getLockMapAsArray()

	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
	header, _ := tr.GetString("locks_locktypes_header")
	_, err := msg.Reply(b, strings.TrimRight(header, " -\n")+"\n• "+strings.Join(_locktypes, "\n• "), formatting.Shtml())
	if err != nil {
		log.Error(err)
		return err
	}

	return ext.EndGroups
}

func (m moduleStruct) locks(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	if chat_status.CheckDisabledCmd(b, msg, "locks") {
		return ext.EndGroups
	}
	chat := chat_status.IsUserConnected(b, ctx, true, true)
	if chat == nil {
		return ext.EndGroups
	}
	ctx.EffectiveChat = chat

	_, err := msg.Reply(b, m.buildLockTypesMessage(chat.Id), formatting.Shtml())
	if err != nil {
		log.Error(err)
		return err
	}

	return ext.EndGroups
}

// lockWrites holds the lock repository write the apply function calls. It is a variable only
// so a test can make the write fail.
var lockWrites = struct {
	Update func(chatID int64, kind string, on bool) error
}{
	Update: locks.UpdateLock,
}

// errLockUnknownType is the error of a lock kind that /lock and /unlock do not know.
var errLockUnknownType = errors.New("unknown lock type")

// lockApplyOutcome is the result of applyLock. The zero value is a stored write.
type lockApplyOutcome int

const (
	lockApplied lockApplyOutcome = iota
	lockUnknownType
	lockSaveFailed
)

// lockApplyResult is what applyLock returns: the outcome, the chat's lock map read back after
// the write (nil when the outcome is not lockApplied or the read-back failed, because the write
// itself succeeded) and the error of a refused kind or a failed write.
type lockApplyResult struct {
	Outcome lockApplyOutcome
	Locks   map[string]bool
	Err     error
}

// applyLock stores one lock of a chat: kind is a name of /locktypes (a lock or a restriction)
// and on is the absolute value, so a repeated call stores the same row. It is the one write path
// of /lock, /unlock and the Locks page. A kind outside /locktypes is refused before any write.
// The write is one upsert whose repository function drops locks_map:<chat>, and it makes no
// Telegram call, because a lock is a row the watchers read at the next message.
func applyLock(ctx context.Context, chatID int64, kind string, on bool) lockApplyResult {
	if !slices.Contains(locksModule.getLockMapAsArray(), kind) {
		return lockApplyResult{Outcome: lockUnknownType, Err: errLockUnknownType}
	}
	if err := lockWrites.Update(chatID, kind, on); err != nil {
		// locks.UpdateLock has already logged the failure.
		return lockApplyResult{Outcome: lockSaveFailed, Err: err}
	}
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), greetingApplyTimeout)
	defer cancel()
	stored, err := locks.GetChatLocksCachedContext(readCtx, chatID)
	if err != nil {
		log.Warnf("[Locks] read back locks of chat %d: %v", chatID, err)
		return lockApplyResult{Outcome: lockApplied}
	}
	return lockApplyResult{Outcome: lockApplied, Locks: stored}
}

// applyLockList writes each kind through applyLock and returns the kinds whose write did not
// land, in the order given. /lock and /unlock validate every name before calling it, so a
// kind that fails here is a failed save.
func applyLockList(chatID int64, kinds []string, on bool) []string {
	verb := "unlock"
	if on {
		verb = "lock"
	}
	applyCtx, cancel := greetingApplyContext()
	defer cancel()
	failed := make([]string, 0, len(kinds))
	for _, kind := range kinds {
		if res := applyLock(applyCtx, chatID, kind, on); res.Outcome != lockApplied {
			log.Warnf("[Locks] Failed to %s %s in chat %d: %v", verb, kind, chatID, res.Err)
			failed = append(failed, kind)
		}
	}
	return failed
}

// lockCommandAuthorized is the authority decision of /lock and /unlock, made in chat, the connected
// chat (the group itself in a group, the connected group in the bot's private chat): the creator, or
// an administrator with can_restrict_members. An anonymous
// admin is an admin when the chat's AnonAdmin mode is on, and otherwise gets the proof prompt, whose
// tap re-enters the command as the tapper; every other sender is judged by their own ID. A refusal
// is answered here (the responder is silent when the proof prompt was the reply).
func lockCommandAuthorized(b *gotgbot.Bot, ctx *ext.Context, chat *gotgbot.Chat, sender *gotgbot.Sender) bool {
	if sender.IsAnonymousAdmin() {
		if isAdmin, handled := chat_status.CheckAnonymousAdmin(b, ctx, chat); handled && isAdmin {
			return true
		}
	} else if chat_status.RequireUserAdmin(b, ctx, chat, sender.Id()) {
		return requireRestrictRight(b, ctx, chat, sender.Id())
	}
	chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_user_admin_cmd_error", "chat_status_user_admin_button_error", chat_status.WithReplyFallback())
	return false
}

//nolint:dupl // lockPerm has symmetric logic with unlockPerm
func (m moduleStruct) lockPerm(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	connectedChat := chat_status.IsUserConnected(b, ctx, true, true)
	if connectedChat == nil {
		return ext.EndGroups
	}
	ctx.EffectiveChat = connectedChat
	chat := ctx.EffectiveChat
	args := ctx.Args()[1:]

	sender := ctx.EffectiveSender
	if sender == nil {
		return ext.EndGroups
	}

	if !chat_status.RequireBotAdmin(b, ctx, nil) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_bot_not_admin", "", chat_status.WithReply())
		return ext.EndGroups
	}
	if !lockCommandAuthorized(b, ctx, chat, sender) {
		return ext.EndGroups
	}

	if len(args) == 0 {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("locks_what_to_lock")
		_, err := msg.Reply(b, text, formatting.Shtml())
		if err != nil {
			log.Error(err)
			return err
		}
		return ext.EndGroups
	}

	toLock := make([]string, 0, len(args))
	for _, perm := range args {
		if !slices.Contains(m.getLockMapAsArray(), perm) {
			tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
			temp, _ := tr.GetString("locks_invalid_lock_type")
			text := fmt.Sprintf(temp, html.EscapeString(perm))
			_, err := msg.Reply(b, text, formatting.Shtml())
			if err != nil {
				log.Error(err)
				return err
			}
			return ext.EndGroups
		}
		toLock = append(toLock, perm)
	}

	defer commandAudit(b, ctx, chat, settingsPageLocks).done()
	failedLocks := applyLockList(chat.Id, toLock, true)

	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
	if len(failedLocks) > 0 {
		text, _ := tr.GetString("locks_lock_failed")
		_, err := msg.Reply(b, fmt.Sprintf(text, strings.Join(failedLocks, ", ")), formatting.Shtml())
		if err != nil {
			log.Error(err)
			return err
		}
	} else {
		temp, _ := tr.GetString("locks_locked_successfully")
		text := fmt.Sprintf(temp, strings.Join(toLock, "\n• "))
		_, err := msg.Reply(b, text, formatting.Shtml())
		if err != nil {
			log.Error(err)
			return err
		}
	}

	return ext.EndGroups
}

//nolint:dupl // unlockPerm has symmetric logic with lockPerm
func (m moduleStruct) unlockPerm(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	connectedChat := chat_status.IsUserConnected(b, ctx, true, true)
	if connectedChat == nil {
		return ext.EndGroups
	}
	ctx.EffectiveChat = connectedChat
	chat := ctx.EffectiveChat
	args := ctx.Args()[1:]

	sender := ctx.EffectiveSender
	if sender == nil {
		return ext.EndGroups
	}

	if !chat_status.RequireBotAdmin(b, ctx, nil) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_bot_not_admin", "", chat_status.WithReply())
		return ext.EndGroups
	}
	if !lockCommandAuthorized(b, ctx, chat, sender) {
		return ext.EndGroups
	}

	if len(args) == 0 {
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("locks_what_to_unlock")
		_, err := msg.Reply(b, text, formatting.Shtml())
		if err != nil {
			log.Error(err)
			return err
		}
		return ext.EndGroups
	}

	toUnlock := make([]string, 0, len(args))
	for _, perm := range args {
		if !slices.Contains(m.getLockMapAsArray(), perm) {
			tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
			temp, _ := tr.GetString("locks_invalid_lock_type")
			text := fmt.Sprintf(temp, html.EscapeString(perm))
			_, err := msg.Reply(b, text, formatting.Shtml())
			if err != nil {
				log.Error(err)
				return err
			}
			return ext.EndGroups
		}
		toUnlock = append(toUnlock, perm)
	}

	defer commandAudit(b, ctx, chat, settingsPageLocks).done()
	failedLocks := applyLockList(chat.Id, toUnlock, false)

	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
	if len(failedLocks) > 0 {
		text, _ := tr.GetString("locks_unlock_failed")
		_, err := msg.Reply(b, fmt.Sprintf(text, strings.Join(failedLocks, ", ")), formatting.Shtml())
		if err != nil {
			log.Error(err)
			return err
		}
	} else {
		temp, _ := tr.GetString("locks_unlocked_successfully")
		text := fmt.Sprintf(temp, strings.Join(toUnlock, "\n• "))
		_, err := msg.Reply(b, text, formatting.Shtml())
		if err != nil {
			log.Error(err)
			return err
		}
	}

	return ext.EndGroups
}

type chatLocksMemoKey struct{ chatID int64 }

// chatLocksForUpdate is locks.GetChatLocks memoised for the current update, so
// permHandler and restHandler share one lookup. The returned map is shared
// between them and must be treated as read-only.
func chatLocksForUpdate(ctx *ext.Context, chatID int64) map[string]bool {
	return updatememo.Get(updatememo.From(ctx), chatLocksMemoKey{chatID}, func() map[string]bool {
		return locks.GetChatLocks(chatID)
	})
}

// lockSenderExempt reports whether a lock of kind never applies to msg's sender. The linked channel's
// posts (its automatic forwards) are exempt from every lock but the two that are about channel
// senders on purpose, anonchannel and comments, which keep their own rules. Anonymous admins are
// admins and are let through before any lock is looked at (lockWatchSkipsSender).
func lockSenderExempt(sender *gotgbot.Sender, msg *gotgbot.Message, kind string) bool {
	if kind == "anonchannel" || kind == "comments" {
		return false
	}
	return sender.IsLinkedChannel() || (msg != nil && msg.IsAutomaticForward)
}

// lockWatchSkipsSender reports whether the lock watchers leave every message of sender alone: an
// anonymous admin is an admin, and the group's own ID is never a chat member, so the admin and
// member lookups for it could only fail.
func lockWatchSkipsSender(sender *gotgbot.Sender) bool {
	return sender.IsAnonymousAdmin()
}

// anyLockHit reports whether msg trips any lock that is enabled in chatLocks and applies to
// sender. It only inspects the message, so it never calls Telegram or the database.
// The lock named skip is ignored.
func anyLockHit(chatLocks map[string]bool, lockFilters map[string]filters.Message, msg *gotgbot.Message, skip string, sender *gotgbot.Sender) bool {
	for key, filter := range lockFilters {
		if key != skip && chatLocks[key] && !lockSenderExempt(sender, msg, key) && filter(msg) {
			return true
		}
	}
	return false
}

// commentMemberTTL is how long a confirmed member is not asked about again under the comments lock,
// so a member who leaves can comment for that long at most. Chosen by the author, not measured.
const commentMemberTTL = 10 * time.Minute

// commentMembers holds the confirmed members in this process while Redis cannot.
var commentMembers forwardBlockTable[[2]int64]

// commentWarn lets one line per chat and hour through about a membership Telegram did not answer.
var commentWarn = memberDeleteWarnGate{label: "the comments lock log"}

// commentFromOutside reports a sender Telegram says is not in the group: the comments lock deletes
// their message. A channel posting as itself is never a member; an answer that is no answer is not a
// no, so the message stays.
func commentFromOutside(b *gotgbot.Bot, chat *gotgbot.Chat, senderID int64) bool {
	if senderID <= 0 {
		return true
	}
	if commentMemberKnown(chat.Id, senderID) {
		return false
	}
	member, err := chat_status.IsUserInChatWithError(b, chat, senderID)
	if err != nil {
		if commentWarn.allow(chat.Id, time.Now()) {
			log.Warnf("[Locks] the membership of user %d in chat %d is unknown, the comment stays: %s", senderID, chat.Id, escalationErrClass(err))
		}
		return false
	}
	if member {
		commentMemberSet(chat.Id, senderID)
	}
	return !member
}

func commentMemberKey(chatID, userID int64) string {
	return "xenobot:mod:member:{" + strconv.FormatInt(chatID, 10) + "}:" + strconv.FormatInt(userID, 10)
}

func commentMemberKnown(chatID, userID int64) bool {
	if client := modRedisClient(); client != nil {
		ctx, cancel := context.WithTimeout(context.Background(), raidRedisTimeout)
		defer cancel()
		if n, err := client.Exists(ctx, commentMemberKey(chatID, userID)).Result(); err == nil {
			return n > 0
		}
	}
	_, known := commentMembers.live([2]int64{chatID, userID}, deletionNow())
	return known
}

func commentMemberSet(chatID, userID int64) {
	if client := modRedisClient(); client != nil {
		ctx, cancel := context.WithTimeout(context.Background(), raidRedisTimeout)
		defer cancel()
		if client.Set(ctx, commentMemberKey(chatID, userID), 1, commentMemberTTL).Err() == nil {
			return
		}
	}
	now := deletionNow()
	commentMembers.put([2]int64{chatID, userID}, forwardBlockEntry{expires: now.Add(commentMemberTTL)}, now)
}

func (moduleStruct) restHandler(b *gotgbot.Bot, ctx *ext.Context) error {
	chat := ctx.EffectiveChat
	msg := ctx.EffectiveMessage
	sender := ctx.EffectiveSender

	if sender == nil {
		return ext.ContinueGroups
	}

	chatLocks := locksForMessage(b, ctx, chatLocksForUpdate(ctx, chat.Id))
	// Pure in-memory check first so unlocked content never pays for the
	// admin/approval/bot-permission lookups below.
	if !anyLockHit(chatLocks, restrMap, msg, "", sender) || lockWatchSkipsSender(sender) {
		return ext.ContinueGroups
	}

	senderID := sender.Id()

	if chat_status.IsUserAdminForUpdate(b, ctx, chat.Id, senderID) {
		return ext.ContinueGroups
	}
	if senderID > 0 && chat_status.IsApprovedForUpdate(b, ctx, chat.Id, senderID) {
		return ext.ContinueGroups
	}

	// The chat is passed in: the context lookup reads only a new message, so an edit would find none.
	if !chat_status.CanBotDelete(b, ctx, chat) {
		return ext.ContinueGroups
	}

	for restr, filter := range restrMap {
		if !filter(msg) || !chatLocks[restr] || lockSenderExempt(sender, msg, restr) {
			continue
		}

		// but skip Telegram's system account (777000) which forwards channel posts
		if restr == "comments" {
			if msg.From != nil && msg.From.Id == 777000 {
				continue
			}
			if !commentFromOutside(b, chat, senderID) {
				continue
			}
		}

		markUpdateModerated(ctx)
		lockDelete(b, ctx, msg, restr)
		break
	}

	return ext.ContinueGroups
}

func (moduleStruct) permHandler(b *gotgbot.Bot, ctx *ext.Context) error {
	chat := ctx.EffectiveChat
	msg := ctx.EffectiveMessage
	sender := ctx.EffectiveSender

	if sender == nil {
		return ext.ContinueGroups
	}

	chatLocks := chatLocksForUpdate(ctx, chat.Id)
	// Pure in-memory check first so unlocked content never pays for the
	// admin/approval/bot-permission lookups below.
	if !anyLockHit(chatLocks, lockMap, msg, "bots", sender) || lockWatchSkipsSender(sender) {
		return ext.ContinueGroups
	}

	senderID := sender.Id()

	if chat_status.IsUserAdminForUpdate(b, ctx, chat.Id, senderID) {
		return ext.ContinueGroups
	}
	if senderID > 0 && chat_status.IsApprovedForUpdate(b, ctx, chat.Id, senderID) {
		return ext.ContinueGroups
	}

	// The chat is passed in: the context lookup reads only a new message, so an edit would find none.
	if !chat_status.CanBotDelete(b, ctx, chat) {
		return ext.ContinueGroups
	}

	for perm, filter := range lockMap {
		if !filter(msg) || !chatLocks[perm] || lockSenderExempt(sender, msg, perm) {
			continue
		}

		if perm == "bots" {
			continue
		}
		if perm == "url" && linksTrusted(msg) {
			continue
		}

		markUpdateModerated(ctx)
		lockDelete(b, ctx, msg, perm)
		break
	}

	return ext.ContinueGroups
}

// lockDelete removes a message a lock forbids.
func lockDelete(b *gotgbot.Bot, ctx *ext.Context, msg *gotgbot.Message, lock string) {
	removed := modDeleteJudged(b, ctx, msg)
	if modIsEdit(ctx) && removed.gone {
		// The log watcher recorded the earlier text and skips this edit.
		chatForgetModerated(msg.Chat.Id, msg.MessageId)
	}
	if removed.confirmed && removed.first {
		logLockDelete(b, ctx, msg, lock)
	}
}

func (moduleStruct) botLockHandler(b *gotgbot.Bot, ctx *ext.Context) error {
	chat := ctx.EffectiveChat
	sender := ctx.EffectiveSender
	mem := ctx.ChatMember.NewChatMember.MergeChatMember().User

	if !locks.IsPermLocked(chat.Id, "bots") {
		return ext.ContinueGroups
	}

	var senderID int64
	if sender != nil {
		senderID = sender.Id()
	}

	if senderID > 0 && chat_status.IsUserAdmin(b, chat.Id, senderID) {
		return ext.ContinueGroups
	}
	if senderID > 0 && chat_status.IsApproved(b, chat.Id, senderID) {
		return ext.ContinueGroups
	}

	if !chat_status.IsBotAdmin(b, ctx, nil) {
		tr := i18n.MustNewTranslator(lang.GetLanguage(&ext.Context{EffectiveChat: chat}))
		text, _ := tr.GetString("locks_bot_lock_no_permission")
		_, err := b.SendMessage(chat.Id, text, formatting.Shtml())
		if err != nil {
			log.Error(err)
			return err
		}
		return ext.ContinueGroups
	}
	if !chat_status.CanBotRestrict(b, ctx, nil) {
		chat_status.NewPermissionResponder(b).Respond(ctx, "chat_status_bot_restrict_group_error", "chat_status_bot_restrict_error")
		return ext.ContinueGroups
	}

	_, err := chat.BanMember(b, mem.Id, nil)
	if err != nil {
		log.Error(err)
		return err
	}
	var adder *gotgbot.User
	if sender != nil {
		adder = sender.User
	}
	logBotLockBan(b, chat, mem, logActorOf(ctx, adder))

	tr := i18n.MustNewTranslator(lang.GetLanguage(&ext.Context{EffectiveChat: chat}))
	text, _ := tr.GetString("locks_bot_only_admins")
	_, err = b.SendMessage(chat.Id, text, formatting.Shtml())
	if err != nil {
		log.Error(err)
		return err
	}

	return ext.ContinueGroups
}

func LoadLocks(dispatcher *ext.Dispatcher) {
	SetModuleEnabled(locksModule.moduleName, true)

	dispatcher.AddHandler(helpers.NewBotCommand("lock", locksModule.lockPerm))
	dispatcher.AddHandler(helpers.NewBotCommand("unlock", locksModule.unlockPerm))
	dispatcher.AddHandler(helpers.NewBotCommand("locktypes", locksModule.locktypes))
	helpers.AddCmdToDisableable("locktypes")
	dispatcher.AddHandler(helpers.NewBotCommand("locks", locksModule.locks))
	helpers.AddCmdToDisableable("locks")
	// Both watchers see edits too, so a message edited into locked content is judged like a new one.
	dispatcher.AddHandlerToGroup(handlers.NewMessage(message.All, unlessCommandJudged(locksModule.permHandler)).SetAllowEdited(true), locksModule.permHandlerGroup)
	dispatcher.AddHandlerToGroup(handlers.NewMessage(message.All, unlessCommandJudged(locksModule.restHandler)).SetAllowEdited(true), locksModule.restrHandlerGroup)
	dispatcher.AddHandler(
		handlers.NewChatMember(
			func(u *gotgbot.ChatMemberUpdated) bool {
				mem := u.NewChatMember.MergeChatMember()
				oldMem := u.OldChatMember.MergeChatMember()
				return mem.User.IsBot && mem.Status == "member" && oldMem.Status == "left"
			},
			locksModule.botLockHandler,
		),
	)
}

func init() {
	RegisterLegacyModule("Locks", 130, LoadLocks)
	// Raw handlers that make every check themselves: after the proof tap they re-enter with the
	// tapper as the sender, who is checked live like anyone else.
	RegisterAnonymousAdminHandler("lock", locksModule.lockPerm)
	RegisterAnonymousAdminHandler("unlock", locksModule.unlockPerm)
}
