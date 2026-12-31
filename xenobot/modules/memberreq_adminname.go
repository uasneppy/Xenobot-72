package modules

import (
	"context"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/imitation"
)

// The member requirement against imitating an administrator. It judges the member's names
// against the names of the group's cached administrator list. Bots, anonymous
// administrators (whose names must not be revealed even through a punishment), deleted
// accounts and the member themselves are never compared. A list that is not cached, is empty
// or says the bot is no administrator is unknown, which punishes nobody. Nothing here logs a
// name.

// memberReqAdmins is what the cache holds about the administrators of a group.
type memberReqAdmins struct {
	// cached is true when the cache has an answer of any kind, so loading again is useless
	// until it expires.
	cached bool
	// known is true when the answer is a real, non-empty list.
	known bool
	// people are the administrators a member can imitate.
	people []imitation.Person
}

// memberReqAdminList is the cached admin list read, a variable so a test can name the
// administrators.
var memberReqAdminList = cache.GetAdminCacheList

// memberReqAdminsOf reads the cached admin list of chatID, leaving userID out. It never calls
// Telegram.
func memberReqAdminsOf(chatID, userID int64) memberReqAdmins {
	ok, list := memberReqAdminList(chatID)
	if !ok || !list.Cached {
		return memberReqAdmins{}
	}
	if list.Negative || len(list.UserInfo) == 0 {
		return memberReqAdmins{cached: true}
	}
	admins := memberReqAdmins{cached: true, known: true}
	for i := range list.UserInfo {
		admin := &list.UserInfo[i]
		u := admin.User
		deleted := isDeletedAccount(u.FirstName) && u.LastName == "" && u.Username == ""
		if u.IsBot || admin.IsAnonymous || u.Id == userID || deleted {
			continue
		}
		admins.people = append(admins.people, imitation.Person{First: u.FirstName, Last: u.LastName, Username: u.Username})
	}
	return admins
}

// hash changes when an administrator who can be imitated is added, removed or renamed. It is
// empty while the list is unknown.
func (a memberReqAdmins) hash() string {
	if !a.known {
		return ""
	}
	return imitation.Hash(a.people)
}

// verdict judges names against the list.
func (a memberReqAdmins) verdict(names memberReqNames) memberReqVerdict {
	if !a.known {
		return memberReqUnknown
	}
	if imitation.Imitates(imitation.Person{First: names.First, Last: names.Last, Username: names.Username}, a.people) {
		return memberReqBreach
	}
	return memberReqPass
}

// memberReqAdminNameRule is the rule's Lookup, run by the executor, the held release and "I
// fixed it": the cached list, loaded first through the shared loader when the cache has no
// entry (one load per chat however many members wait for it, with a backoff after a load
// that stored nothing).
func memberReqAdminNameRule(ctx context.Context, b *gotgbot.Bot, chatID, userID int64, mode memberReqLookupMode) memberReqVerdict {
	if mode.Names == nil {
		return memberReqUnknown
	}
	admins := memberReqAdminsOf(chatID, userID)
	if !admins.cached {
		memberReqNoteFlight(ctx)
		memberDeletionWarmAdminList(ctx, b, chatID)
		admins = memberReqAdminsOf(chatID, userID)
	}
	return admins.verdict(*mode.Names)
}
