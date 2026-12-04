package modules

import (
	"context"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/approvals"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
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

// chatLiveMemberRole fetches live, uncached member status from Telegram via lockdownLiveMember.
// A variable only so tests can swap or inject lookup failures deterministically.
var chatLiveMemberRole = chatLookupLiveMemberRole

func chatLookupLiveMemberRole(b *gotgbot.Bot, chatID, userID int64) (chatMemberRole, error) {
	if b == nil || userID <= 0 || staffServiceUserIDs[userID] {
		return chatRoleNone, nil
	}
	member, err := lockdownLiveMember(b, chatID, userID)
	if err != nil {
		return chatRoleNone, err
	}
	return chatRoleFromMember(member), nil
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
	switch audience {
	case chatconv.AudienceAdminsApproved:
		if role == chatRoleAdmin || role == chatRoleOwner {
			return true
		}
		approved, err := chatAudienceApproved(ctx, chatID, userID)
		if err != nil {
			log.WithFields(log.Fields{"chat_id": chatID, "user_id": userID}).Debug("[Chat] the approvals could not be read, failing closed")
			return false
		}
		return approved
	case chatconv.AudienceAdminsOnly:
		return role == chatRoleAdmin || role == chatRoleOwner
	case chatconv.AudienceOwnerOnly:
		return role == chatRoleOwner
	default:
		return false
	}
}

// chatAudienceAllows enforces Level 1 access (Everyone, Admins+Approved, AdminsOnly, OwnerOnly)
// using live lockdownLiveMember verification and failing closed on any lookup error. Service
// accounts (777000, GroupAnonymousBot, Channel_Bot) and non-positive user IDs are always denied.
func chatAudienceAllows(ctx context.Context, b *gotgbot.Bot, audience int, chatID, userID int64) bool {
	if userID <= 0 || staffServiceUserIDs[userID] {
		return false
	}
	if audience == chatconv.AudienceEveryone {
		return true
	}
	role, err := chatLiveMemberRole(b, chatID, userID)
	return chatAudienceAllowsWithRole(ctx, audience, chatID, userID, role, err)
}

// chatResolveTurnAuthority resolves both Level 1 access and Level 2 directive trust in at most one
// live getChatMember call for addressed conversation turns. In Everyone mode, any lookup error
// fails closed on trust (trusted = false -> [UNTRUSTED]) without blocking conversation access.
func chatResolveTurnAuthority(ctx context.Context, b *gotgbot.Bot, conv chatconv.Settings, chatID, userID int64) (allowed, trusted bool) {
	if userID <= 0 || staffServiceUserIDs[userID] {
		return false, false
	}
	role, err := chatLiveMemberRole(b, chatID, userID)
	if !chatAudienceAllowsWithRole(ctx, conv.Audience, chatID, userID, role, err) {
		return false, false
	}
	return true, err == nil && chatRoleIsTrusted(role, conv.TrustLevel)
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
