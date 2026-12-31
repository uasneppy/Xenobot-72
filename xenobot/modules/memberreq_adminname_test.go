//go:build testtools

package modules

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/memberreq"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

// mreqAdminsStub names the administrators of the environment's group as the admin cache would.
// loaded is what a load stores: until then the cache has no entry.
type mreqAdminsStub struct {
	entry  *cache.AdminCache
	loaded *cache.AdminCache
	loads  int
}

func mreqAdminEntry(admins ...gotgbot.MergedChatMember) *cache.AdminCache {
	return &cache.AdminCache{UserInfo: admins, Cached: true}
}

func mreqAdmin(first, last, username string) gotgbot.MergedChatMember {
	return gotgbot.MergedChatMember{
		Status: gotgbot.ChatMemberStatusAdministrator,
		User:   gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: first, LastName: last, Username: username},
	}
}

func installAdminsStub(t *testing.T, chatID int64, stub *mreqAdminsStub) {
	t.Helper()
	real := memberReqAdminList
	mreqSwap(t, &memberReqAdminList, func(id int64) (bool, cache.AdminCache) {
		if id != chatID {
			return real(id)
		}
		if stub.entry == nil {
			return false, cache.AdminCache{}
		}
		return true, *stub.entry
	})
	mreqSwap(t, &memberDeletionAdminWarm, func(*gotgbot.Bot, int64) {
		stub.loads++
		stub.entry = stub.loaded
	})
	clearWarmBackoff := func() {
		memberDeletionWarmBackoff.mu.Lock()
		defer memberDeletionWarmBackoff.mu.Unlock()
		memberDeletionWarmBackoff.until = nil
	}
	clearWarmBackoff()
	t.Cleanup(clearWarmBackoff)
}

// newAdminRuleEnv is a group with the administrator name rule set to action and one
// administrator, John Smith, in the cached list.
func newAdminRuleEnv(t *testing.T, action int) (*memberReqEnv, *mreqAdminsStub) {
	t.Helper()
	env := newMemberReqEnv(t)
	env.loadMemberReq()
	env.mreqRules(map[memberreq.Rule]int{memberreq.RuleAdmin: action})
	stub := &mreqAdminsStub{entry: mreqAdminEntry(mreqAdmin("John", "Smith", "john_smith"))}
	installAdminsStub(t, env.chat.Id, stub)
	return env, stub
}

func (e *memberReqEnv) adminRuleSay(user gotgbot.User) {
	e.t.Helper()
	e.mreqSend(user, "hello")
	memberReqJobs.wait()
}

func TestMemberReqAdminNameList(t *testing.T) {
	self := mreqAdmin("Self", "Person", "")
	bot := mreqAdmin("Helper", "Bot", "helper_bot")
	bot.User.IsBot = true
	anonymous := mreqAdmin("Hidden", "Person", "hidden_person")
	anonymous.IsAnonymous = true
	entry := mreqAdminEntry(self, bot, anonymous, mreqAdmin("Deleted Account", "", ""), mreqAdmin("John", "Smith", ""))
	const chatID = -1009990001
	stub := &mreqAdminsStub{entry: entry}
	installAdminsStub(t, chatID, stub)

	admins := memberReqAdminsOf(chatID, self.User.Id)
	if !admins.cached || !admins.known || len(admins.people) != 1 || admins.people[0].First != "John" {
		t.Fatalf("admins = %+v, want John Smith alone", admins)
	}
	for name, names := range map[string]memberReqNames{
		"the anonymous admin": {First: "Hidden", Last: "Person"},
		"a bot":               {First: "Helper", Last: "Bot"},
		"the member":          {First: "Self", Last: "Person"},
	} {
		if got := admins.verdict(names); got != memberReqPass {
			t.Errorf("a copy of %s = %v, want pass", name, got)
		}
	}
	for name, state := range map[string]*cache.AdminCache{
		"no entry": nil, "bot not an administrator": {Cached: true, Negative: true}, "empty": {Cached: true},
	} {
		stub.entry = state
		if got := memberReqAdminsOf(chatID, 1); got.verdict(memberReqNames{First: "John", Last: "Smith"}) != memberReqUnknown || got.hash() != "" {
			t.Errorf("%s: %+v, want unknown with no hash", name, got)
		}
	}
}

func TestMemberReqAdminNameMuteAndFix(t *testing.T) {
	env, _ := newAdminRuleEnv(t, models.RequirementActionMute)
	member := env.mreqMember("Jоhn", "Smith | Admin", "someone")

	env.adminRuleSay(member)

	hold := env.mreqHold(member.Id)
	if hold == nil || hold.Rules != mreqBitOf(t, "ad") || hold.PunishedAt == nil {
		t.Fatalf("hold = %+v, want a punished hold of the administrator name rule", hold)
	}
	notices := env.mreqNotices()
	if len(notices) != 1 {
		t.Fatalf("notices = %d, want 1", len(notices))
	}
	text := fmt.Sprint(notices[0].Params["text"])
	for _, want := range []string{staffMarker("mreq_rule_admin"), staffMarker("mreq_remedy_admin")} {
		if !strings.Contains(text, want) {
			t.Errorf("notice %q does not contain %q", text, want)
		}
	}
	if strings.Contains(text, "john_smith") {
		t.Errorf("notice %q names the administrator", text)
	}

	env.mreqPressFixed(member, notices[0])
	if env.mreqHold(member.Id) == nil {
		t.Fatal("the hold was released while the name still copies an administrator")
	}
	env.fake.setProfile(member.Id, "Jane", "Doe", "someone")
	env.mreqPressFixed(member, notices[0])
	if hold := env.mreqHold(member.Id); hold != nil {
		t.Fatalf("hold = %+v after the rename, want none", hold)
	}
}

// mreqNamedAdmin lists an administrator with real names in the fake's getChatAdministrators
// answer, so the bot's own loader reads them.
func mreqNamedAdmin(env *memberReqEnv, first, last string) {
	env.t.Helper()
	id := uniqueLinkOwnerID()
	env.listAdmin(env.chat.Id, id)
	env.bot.BotClient = &settingsEditListClient{
		BotClient: env.bot.BotClient,
		overrides: map[[2]int64]string{{env.chat.Id, id}: fmt.Sprintf(
			`{"status":"administrator","user":{"id":%d,"is_bot":false,"first_name":%q,"last_name":%q}}`, id, first, last)},
	}
}

func TestMemberReqAdminNameEndToEnd(t *testing.T) {
	env := mreqJoinEnv(t, map[memberreq.Rule]int{memberreq.RuleAdmin: models.RequirementActionMute}, true)
	env.loadMemberReq()
	mreqNamedAdmin(env, "John", "Smith")
	env.mreqNoAdminList()

	impostor := env.mreqMember("John", "Smith", "impostor")
	env.mreqJoin(impostor)
	env.mreqServiceJoin(impostor)
	memberReqJobs.wait()

	notices := env.mreqNotices()
	if len(notices) != 1 || !strings.Contains(mreqText(notices[0]), staffMarker("mreq_rule_admin")) {
		t.Fatalf("messages = %q, want the one notice of the administrator name rule", env.mreqSentTexts())
	}
	if n := len(env.mreqRestricts(impostor.Id)); n != 1 {
		t.Fatalf("restrictChatMember calls = %d, want one mute", n)
	}

	env.fake.setProfile(impostor.Id, "Jane", "Doe", "impostor")
	renamed := impostor
	renamed.FirstName, renamed.LastName = "Jane", "Doe"
	answers := len(env.mreqAnswers())
	env.mreqPressFixed(renamed, notices[0])
	mreqWantFixedUnmute(t, env, renamed, notices[0], 1, answers, lockdownSnapshotPermissions(t),
		mreqAnswer{Text: staffMarker("mreq_fixed_done")},
		mreqFixedNoticeText(t, env.translator(), "mreq_notice_fixed", renamed))

	before := mreqAIWelcomes(env)
	ordinary := env.mreqMember("Maria", "Garcia", "maria")
	env.mreqJoin(ordinary)
	memberReqJobs.wait()
	if got := mreqAIWelcomes(env); got != before+1 {
		t.Errorf("welcomes = %d, want %d: %q", got, before+1, env.mreqSentTexts())
	}
	if n := len(env.mreqRestricts(ordinary.Id)); n != 0 {
		t.Errorf("restrictChatMember calls for an ordinary name = %d, want none", n)
	}
}

func TestMemberReqAdminNameUnknownList(t *testing.T) {
	env, stub := newAdminRuleEnv(t, models.RequirementActionKick)

	stub.entry = &cache.AdminCache{Cached: true, Negative: true}
	member := env.mreqMember("John", "Smith", "")
	env.adminRuleSay(member)
	if hold := env.mreqHold(member.Id); hold != nil || len(env.mreqWrites()) != 0 {
		t.Fatalf("hold %+v, writes %v with an unusable list, want nothing", hold, env.mreqWrites())
	}
	if n := env.mreqMemberLookups(member.Id); n != 0 {
		t.Errorf("getChatMember calls = %d, want no job at all", n)
	}

	// No entry: the watcher hands the member to a job, which alone may load it.
	stub.entry, stub.loaded = nil, nil
	env.adminRuleSay(member)
	if n := env.mreqMemberLookups(member.Id); n != 1 {
		t.Errorf("getChatMember calls = %d, want the one job", n)
	}
}

// TestMemberReqAdminNameRuleLoads holds the lookup itself: a list the cache has no entry for is
// loaded once and judged, and a load that stored nothing is unknown.
func TestMemberReqAdminNameRuleLoads(t *testing.T) {
	env, stub := newAdminRuleEnv(t, models.RequirementActionBan)
	names := memberReqNames{First: "John", Last: "Smith"}
	ask := func() memberReqVerdict {
		env.mreqNoAdminList()
		return memberReqAdminNameRule(context.Background(), env.bot, env.chat.Id, 1, memberReqLookupMode{Names: &names})
	}

	stub.entry, stub.loaded = nil, nil
	if got := ask(); got != memberReqUnknown || stub.loads != 1 {
		t.Errorf("a load that stored nothing = %v after %d loads, want unknown after 1", got, stub.loads)
	}
	if got := ask(); got != memberReqUnknown || stub.loads != 1 {
		t.Errorf("inside the backoff = %v after %d loads, want unknown and no new load", got, stub.loads)
	}

	memberDeletionWarmBackoff.mu.Lock()
	memberDeletionWarmBackoff.until = nil
	memberDeletionWarmBackoff.mu.Unlock()
	stub.loaded = mreqAdminEntry(mreqAdmin("John", "Smith", ""))
	if got := ask(); got != memberReqBreach || stub.loads != 2 {
		t.Errorf("a loaded list = %v after %d loads, want a breach after 2", got, stub.loads)
	}
}

func TestMemberReqAdminNameNewAdminIsJudged(t *testing.T) {
	env, stub := newAdminRuleEnv(t, models.RequirementActionKick)
	member := env.mreqMember("Maria", "Garcia", "")
	env.adminRuleSay(member)
	if hold := env.mreqHold(member.Id); hold != nil {
		t.Fatalf("hold = %+v for a member who copies nobody", hold)
	}
	key := env.mreqPassKeyOf(member.Id)
	before, err := env.redis.Get(key)
	if err != nil {
		t.Fatalf("no pass value: %v", err)
	}
	stub.entry = mreqAdminEntry(mreqAdmin("John", "Smith", ""), mreqAdmin("Someone", "Else", ""))
	env.adminRuleSay(member)
	if after, _ := env.redis.Get(key); after == before {
		t.Error("the pass value did not change with the administrators")
	}
	stub.entry = mreqAdminEntry(mreqAdmin("Maria", "Garcia", ""))
	env.adminRuleSay(member)
	if len(env.calls("banChatMember")) == 0 && len(env.calls("unbanChatMember")) == 0 {
		t.Error("a member who copies the new administrator was not removed")
	}
}

func TestMemberReqAdminNameOffReadsNothing(t *testing.T) {
	env := newMemberReqEnv(t)
	env.loadMemberReq()
	env.mreqRules(map[memberreq.Rule]int{memberreq.RuleLastName: models.RequirementActionWarn})
	mreqSwap(t, &memberReqAdminList, func(int64) (bool, cache.AdminCache) {
		t.Error("the admin list was read with the rule Off")
		return false, cache.AdminCache{}
	})
	env.adminRuleSay(env.mreqMember("John", "Smith", ""))
}
