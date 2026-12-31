package modules

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/approvals"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
)

// chatMemberRole is a live Telegram chat member status collapsed to the four authority tiers
// enforced across AI access and directive trust checks.
type chatMemberRole int

const (
	chatRoleNone chatMemberRole = iota
	chatRoleMember
	chatRoleAdmin
	chatRoleOwner
)

// chatAudienceApproved reads the approvals; an error is returned for the caller to read as "no".
var chatAudienceApproved = approvals.IsUserApprovedContext

// chatLiveMemberRole reads a member's live status from Telegram, bounded by the caller's context. It
// is never answered from the admin cache; see chatRoleMemo for the one thing remembered. A variable
// only so tests can swap or inject lookup failures deterministically.
var chatLiveMemberRole = chatUnpausedMemberRole

// chatRoleMemoTTL and chatRoleErrorMemoTTL are how long this replica remembers an answer that can only
// keep a person out: a live role that is neither creator nor administrator, and a lookup that failed.
// They bound how often a member can make the bot ask Telegram about them; a promotion is seen once the
// memory ends. An administrator's or the owner's answer is never remembered, so a demotion acts at the
// very next check. Variables only so a test can move them.
var (
	chatRoleMemoTTL      = 20 * time.Second
	chatRoleErrorMemoTTL = 5 * time.Second
	chatRoleNow          = time.Now
)

// chatRoleMemoMax bounds the memory: a full one with nothing to forget remembers nothing new.
const chatRoleMemoMax = 10000

type chatRoleKey struct{ chatID, userID int64 }

type chatRoleSeen struct {
	role  chatMemberRole
	err   error
	until time.Time
}

var chatRoleMemo = struct {
	sync.Mutex
	seen map[chatRoleKey]chatRoleSeen
}{seen: map[chatRoleKey]chatRoleSeen{}}

func chatRoleRemembered(key chatRoleKey) (chatRoleSeen, bool) {
	chatRoleMemo.Lock()
	defer chatRoleMemo.Unlock()
	seen, ok := chatRoleMemo.seen[key]
	if ok && !chatRoleNow().Before(seen.until) {
		delete(chatRoleMemo.seen, key)
		return chatRoleSeen{}, false
	}
	return seen, ok
}

func chatRoleRemember(key chatRoleKey, role chatMemberRole, err error) {
	ttl := chatRoleMemoTTL
	switch {
	case err != nil:
		ttl = chatRoleErrorMemoTTL
	case role == chatRoleAdmin || role == chatRoleOwner:
		return
	}
	now := chatRoleNow()
	chatRoleMemo.Lock()
	defer chatRoleMemo.Unlock()
	if len(chatRoleMemo.seen) >= chatRoleMemoMax {
		for k, seen := range chatRoleMemo.seen {
			if !now.Before(seen.until) {
				delete(chatRoleMemo.seen, k)
			}
		}
		if len(chatRoleMemo.seen) >= chatRoleMemoMax {
			return
		}
	}
	chatRoleMemo.seen[key] = chatRoleSeen{role: role, err: err, until: now.Add(ttl)}
}

// chatUnpausedMemberRole is chatLookupLiveMemberRole with an admin the admin guard has paused read
// as a plain member. The pause is asked every time, so the role memo never outlives its end.
func chatUnpausedMemberRole(ctx context.Context, b *gotgbot.Bot, chatID, userID int64) (chatMemberRole, error) {
	role, err := chatLookupLiveMemberRole(ctx, b, chatID, userID)
	if role == chatRoleAdmin && chat_status.IsPaused(chatID, userID) {
		return chatRoleNone, err
	}
	return role, err
}

func chatLookupLiveMemberRole(ctx context.Context, b *gotgbot.Bot, chatID, userID int64) (chatMemberRole, error) {
	if b == nil || userID <= 0 || staffServiceUserIDs[userID] {
		return chatRoleNone, nil
	}
	key := chatRoleKey{chatID: chatID, userID: userID}
	if seen, ok := chatRoleRemembered(key); ok {
		return seen.role, seen.err
	}
	member, err := lockdownLiveMemberContext(ctx, b, chatID, userID)
	if err != nil {
		// A call the caller cancelled (a shutdown) says nothing about the member.
		if !errors.Is(ctx.Err(), context.Canceled) {
			chatRoleRemember(key, chatRoleNone, err)
		}
		return chatRoleNone, err
	}
	role := chatRoleFromMember(member)
	chatRoleRemember(key, role, nil)
	return role, nil
}

func chatRoleFromMember(member gotgbot.MergedChatMember) chatMemberRole {
	switch member.Status {
	case gotgbot.ChatMemberStatusCreator:
		return chatRoleOwner
	case gotgbot.ChatMemberStatusAdministrator:
		return chatRoleAdmin
	case gotgbot.ChatMemberStatusMember:
		return chatRoleMember
	case gotgbot.ChatMemberStatusRestricted:
		if member.IsMember {
			return chatRoleMember
		}
		return chatRoleNone
	default:
		return chatRoleNone
	}
}

func chatRoleIsTrusted(role chatMemberRole, trustLevel int) bool {
	if trustLevel == chatconv.TrustOwnerOnly {
		return role == chatRoleOwner
	}
	return role == chatRoleAdmin || role == chatRoleOwner
}

func chatAudienceAllowsWithRole(ctx context.Context, audience int, chatID, userID int64, role chatMemberRole, roleErr error) bool {
	if userID <= 0 || staffServiceUserIDs[userID] {
		return false
	}
	if audience == chatconv.AudienceEveryone {
		return true
	}
	if roleErr != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "user_id": userID}).Debug("[Chat] live member authority lookup failed, failing closed")
		return false
	}
	allowed, err := chatAudienceCheck(ctx, audience, chatID, userID, role)
	if err != nil {
		log.WithFields(log.Fields{"chat_id": chatID, "user_id": userID}).Debug("[Chat] the approvals could not be read, failing closed")
		return false
	}
	return allowed
}

// chatAudienceCheck judges a member whose live role has been read against the audience. An error means
// the member could not be judged (the approvals could not be read): a door refuses then, and a caller
// that would lose something by refusing waits instead.
func chatAudienceCheck(ctx context.Context, audience int, chatID, userID int64, role chatMemberRole) (bool, error) {
	admin := role == chatRoleAdmin || role == chatRoleOwner
	switch audience {
	case chatconv.AudienceEveryone:
		return true, nil
	case chatconv.AudienceAdminsApproved:
		if admin {
			return true, nil
		}
		return chatAudienceApproved(ctx, chatID, userID)
	case chatconv.AudienceAdminsOnly:
		return admin, nil
	case chatconv.AudienceOwnerOnly:
		return role == chatRoleOwner, nil
	default:
		return false, nil
	}
}

// chatAudienceAllows enforces Level 1 access (Everyone, Admins+Approved, AdminsOnly, OwnerOnly) from the
// member's live status, failing closed on any lookup error. Service accounts (777000,
// GroupAnonymousBot, Channel_Bot) and non-positive user IDs are always denied.
func chatAudienceAllows(ctx context.Context, b *gotgbot.Bot, audience int, chatID, userID int64) bool {
	if userID <= 0 || staffServiceUserIDs[userID] {
		return false
	}
	if audience == chatconv.AudienceEveryone {
		return true
	}
	role, err := chatLiveMemberRole(ctx, b, chatID, userID)
	return chatAudienceAllowsWithRole(ctx, audience, chatID, userID, role, err)
}

// chatTurnAuthority is what is known about an addressed turn's speaker when the turn is accepted: the
// group's trust level, and the live role when the audience needed it.
type chatTurnAuthority struct {
	trustLevel int
	role       chatMemberRole
	roleRead   bool
}

// chatResolveTurnAuthority is Level 1 access for an addressed conversation turn. Where everyone may talk
// it asks Telegram nothing: the speaker's directive trust is read later by chatSpeakerTrusted, once the
// cooldown and the budgets have passed. Otherwise the one lookup made here serves both levels.
func chatResolveTurnAuthority(ctx context.Context, b *gotgbot.Bot, conv chatconv.Settings, chatID, userID int64) (chatTurnAuthority, bool) {
	authority := chatTurnAuthority{trustLevel: conv.TrustLevel}
	if userID <= 0 || staffServiceUserIDs[userID] {
		return authority, false
	}
	if conv.Audience == chatconv.AudienceEveryone {
		return authority, true
	}
	role, err := chatLiveMemberRole(ctx, b, chatID, userID)
	if !chatAudienceAllowsWithRole(ctx, conv.Audience, chatID, userID, role, err) {
		return authority, false
	}
	authority.role, authority.roleRead = role, err == nil
	return authority, true
}

// chatSpeakerTrusted is Level 2 directive trust for an accepted turn. It reads the live role when
// accepting the turn did not; a failed lookup is untrusted and never stops the reply.
func chatSpeakerTrusted(ctx context.Context, b *gotgbot.Bot, chatID, userID int64, authority chatTurnAuthority) bool {
	if userID <= 0 || staffServiceUserIDs[userID] {
		return false
	}
	role := authority.role
	if !authority.roleRead {
		read, err := chatLiveMemberRole(ctx, b, chatID, userID)
		if err != nil {
			log.WithFields(log.Fields{"chat_id": chatID, "user_id": userID}).Debug("[Chat] live member authority lookup failed, speaker untrusted")
			return false
		}
		role = read
	}
	return chatRoleIsTrusted(role, authority.trustLevel)
}

// chatReactionSenderAllowed validates that a reaction update came from a real non-bot user (rejecting
// anonymous ActorChat actors and Telegram service accounts such as 777000).
func chatReactionSenderAllowed(mru *gotgbot.MessageReactionUpdated) (int64, bool) {
	if mru == nil || mru.User == nil || mru.User.IsBot || mru.ActorChat != nil {
		return 0, false
	}
	userID := mru.User.Id
	if userID <= 0 || staffServiceUserIDs[userID] {
		return 0, false
	}
	return userID, true
}
