//go:build testtools

package modules

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/approvals"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/newcomers"
	"github.com/uasneppy/Xenobot-72/xenobot/db/spammarks"
	"github.com/uasneppy/Xenobot-72/xenobot/db/staff"
)

const repeatText = "Earn a fortune from home, ask me how today"

func repeatMessage(m *gotgbot.Message) { m.Text = repeatText }

func repeatRedis(t *testing.T) *miniredis.Miniredis {
	t.Helper()
	server := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	mreqSwap(t, &modRedisClient, func() *redis.Client { return rdb })
	return server
}

func repeatRule(t *testing.T, chatID int64, action int) {
	t.Helper()
	if _, err := newcomers.Set(context.Background(), chatID, 1, func(s *newcomers.Settings) { s.RepeatAction = action }); err != nil {
		t.Fatal(err)
	}
}

func newRepeatEnv(t *testing.T, action int) *newcomerRuleEnv {
	t.Helper()
	env := newNewcomerRuleEnv(t)
	repeatRule(t, env.chat.Id, action)
	return env
}

func (e *newcomerRuleEnv) post(userID int64) gotgbot.Message {
	msg := e.from(userID, repeatMessage)
	e.deliver(msg, false)
	return msg
}

func (e *newcomerRuleEnv) muted() []int64 {
	var ids []int64
	for _, call := range e.client.callsFor("restrictChatMember") {
		id, _ := strconv.ParseInt(fmt.Sprint(call.Params["user_id"]), 10, 64)
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func (e *newcomerRuleEnv) recordOf(userID int64) []string {
	var out []string
	for _, r := range e.records() {
		if r.TargetID == userID {
			if r.Source != modrecords.SourceRepeat || r.ActorKind != modrecords.ActorRule {
				e.t.Errorf("record = %+v", r)
			}
			out = append(out, r.Action+" "+r.Reason[strings.LastIndexByte(r.Reason, ' ')+1:])
		}
	}
	slices.Sort(out)
	return out
}

func TestRepeatByOneMember(t *testing.T) {
	repeatRedis(t)
	env := newRepeatEnv(t, newcomers.RepeatDeleteMute)
	member := uniqueLinkOwnerID() // established: no row

	env.post(member)
	second := env.post(member)
	env.deliver(second, false) // redelivered
	if env.deleted() != 0 {
		t.Fatal("two copies were enough")
	}
	env.post(member)
	if calls := env.client.callsFor("deleteMessages"); len(calls) != 1 || env.deleted() != 3 {
		t.Fatalf("deleteMessages calls %d, deleted %d, want 1 and 3", len(calls), env.deleted())
	}
	if got := env.muted(); !slices.Equal(got, []int64{member}) {
		t.Fatalf("muted = %v", got)
	}
	if got := env.client.callsFor("restrictChatMember")[0].Params["until_date"]; got == nil {
		t.Fatal("the mute has no end")
	}
	notices := env.notices()
	if len(notices) != 1 || !strings.Contains(notices[0], "New&lt;b&gt;") {
		t.Fatalf("notices = %q", notices)
	}
	if got := env.recordOf(member); !slices.Equal(got, []string{"mute 3"}) {
		t.Fatalf("records = %v", got)
	}

	env.post(member)
	if env.deleted() != 4 || len(env.muted()) != 1 || len(env.records()) != 1 || len(env.notices()) != 1 {
		t.Fatalf("a later copy: deleted %d, mutes %d, records %d, notices %d",
			env.deleted(), len(env.muted()), len(env.records()), len(env.notices()))
	}
}

func TestRepeatBySeveralMembers(t *testing.T) {
	repeatRedis(t)
	env := newRepeatEnv(t, newcomers.RepeatDeleteMute)
	old, fresh, other := uniqueLinkOwnerID(), env.member(0), env.member(0)

	env.post(old)
	env.post(fresh)
	env.post(other)
	if env.deleted() != 3 {
		t.Fatalf("deleted = %d, want 3", env.deleted())
	}
	want := []int64{fresh, other}
	slices.Sort(want)
	if got := env.muted(); !slices.Equal(got, want) {
		t.Fatalf("muted = %v, want the new members %v", got, want)
	}
	notices := env.notices()
	if len(notices) != 1 || strings.Contains(notices[0], "tg://user") {
		t.Fatalf("notices = %q", notices)
	}
	if got := env.recordOf(old); !slices.Equal(got, []string{"delete 1"}) {
		t.Fatalf("records of the established member = %v", got)
	}

	// Later copies go at once; only a new poster is muted.
	late, trusted := env.member(0), uniqueLinkOwnerID()
	env.post(late)
	env.post(trusted)
	if env.deleted() != 5 || len(env.muted()) != 3 || !slices.Contains(env.muted(), late) || len(env.records()) != 5 {
		t.Fatalf("later copies: deleted %d, muted %v, records %d", env.deleted(), env.muted(), len(env.records()))
	}
}

func TestRepeatReplicasAlbumsAndAIReports(t *testing.T) {
	repeatRedis(t)
	env := newRepeatEnv(t, newcomers.RepeatDelete)
	replica := *env
	replica.dispatcher = ext.NewDispatcher(&ext.DispatcherOpts{})
	LoadBlacklists(replica.dispatcher)
	LoadLockdown(env.dispatcher) // notes the album items

	member := uniqueLinkOwnerID()
	album := func(e *newcomerRuleEnv, group string) (first gotgbot.Message) {
		for i := range 2 {
			msg := e.from(member, func(m *gotgbot.Message) {
				m.MediaGroupId, m.Photo = group, []gotgbot.PhotoSize{{FileId: "p"}}
				if i == 0 {
					m.Caption = repeatText
				}
			})
			env.msgID, replica.msgID = e.msgID, e.msgID
			env.deliver(msg, false)
			if i == 0 {
				first = msg
			}
		}
		return first
	}
	first := album(env, "rep-a")
	replica.deliver(first, false) // redelivered to the other replica
	album(env, "rep-b")
	if env.deleted() != 0 {
		t.Fatal("two albums and a redelivery counted as three copies")
	}
	album(env, "rep-c")
	if env.deleted() != 6 || len(env.client.callsFor("deleteMessages")) != 1 {
		t.Fatalf("deleted = %d, want the six items of three albums", env.deleted())
	}
	if len(env.muted()) != 0 {
		t.Fatalf("delete only muted %v", env.muted())
	}
	if got := env.recordOf(member); !slices.Equal(got, []string{"delete 3"}) {
		t.Fatalf("records = %v", got)
	}
	// The AI filter's late deletion of a message this rule reported says nothing more.
	task := aispamTask{
		bot: env.bot, chat: env.chat, chatID: env.chat.Id, messageID: first.MessageId, itemKey: raidAIItemKey(&first),
		userID: member, user: *first.From, repeatOn: true,
	}
	aispamReportRemoval(context.Background(), task, modRemoval{confirmed: true, first: true})
	if len(env.records()) != 1 {
		t.Fatalf("records = %d after the AI filter's deletion of a reported message", len(env.records()))
	}

	// And the other way round: what the AI filter reported first is not reported again.
	others := []int64{uniqueLinkOwnerID(), uniqueLinkOwnerID(), uniqueLinkOwnerID()}
	say := func(userID int64) gotgbot.Message {
		msg := env.from(userID, func(m *gotgbot.Message) { m.Text = "another advertisement, posted by three" })
		env.deliver(msg, false)
		return msg
	}
	say(others[0])
	say(others[1])
	last := env.from(others[2], func(m *gotgbot.Message) { m.Text = "another advertisement, posted by three" })
	if !modReportClaim(env.chat.Id, raidAIItemKey(&last)) {
		t.Fatal("the claim was taken")
	}
	notices := len(env.notices())
	env.deliver(last, false)
	if len(env.recordOf(others[2])) != 0 || len(env.recordOf(others[0])) != 1 || len(env.notices()) != notices {
		t.Fatalf("after the AI report: records %d, notices %d", len(env.records()), len(env.notices()))
	}
}

func TestRepeatSpares(t *testing.T) {
	server := repeatRedis(t)
	env := newRepeatEnv(t, newcomers.RepeatDeleteMute)
	approved := uniqueLinkOwnerID()
	if err := approvals.AddApprovedUser(env.chat.Id, approved, 1, "test"); err != nil {
		t.Fatal(err)
	}
	untouched := func(name string) {
		t.Helper()
		if env.deleted() != 0 || len(env.muted()) != 0 || len(env.records()) != 0 {
			t.Fatalf("%s: deleted %d, muted %v, records %d", name, env.deleted(), env.muted(), len(env.records()))
		}
	}
	member := uniqueLinkOwnerID()
	for range 4 {
		env.post(env.admin.Id)
		env.post(approved)
		env.deliver(env.from(member, func(m *gotgbot.Message) { m.Text = "good morning all" }), false)
		env.deliver(env.from(member, func(m *gotgbot.Message) { m.Text = "/nosuch " + repeatText }), false)
		env.deliver(env.from(member, repeatMessage), true) // an edit
	}
	untouched("admins, approved, short texts, commands and edits")

	mark := spamFingerprint(moderationViewOf(&gotgbot.Message{Text: repeatText}))
	if err := spammarks.Set(context.Background(), env.chat.Id, mark, spammarks.VerdictGood, 1); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		env.post(member)
	}
	untouched("a text marked as not spam")

	server.FlushAll()
	repeatRule(t, env.chat.Id, newcomers.RepeatOff)
	for range 4 {
		env.post(member)
	}
	untouched("the rule off")
	for _, key := range server.Keys() {
		if strings.HasPrefix(key, "xenobot:mod:rep") {
			t.Errorf("the rule is off and %s was written", key)
		}
	}

	repeatRule(t, env.chat.Id, newcomers.RepeatDeleteMute)
	mreqSwap(t, &modRedisClient, func() *redis.Client { return nil })
	for range 4 {
		env.post(uniqueLinkOwnerID())
	}
	untouched("no Redis")
}

func TestRepeatStaffAlert(t *testing.T) {
	repeatRedis(t)
	env := newRepeatEnv(t, newcomers.RepeatDelete)
	staffChat, owner := uniqueModuleChatID(), uniqueLinkOwnerID()
	groups := []int64{env.chat.Id, uniqueModuleChatID(), uniqueModuleChatID(), uniqueModuleChatID()}
	staffCleanup(t, append([]int64{staffChat}, groups...)...)
	t.Cleanup(func() {
		db.DB.Where("chat_id IN ?", groups).Delete(&models.ChatNewcomerSettings{})
	})
	if _, err := staff.CreateStaffGroup(staffChat, owner, "Staff"); err != nil {
		t.Fatal(err)
	}
	for i, id := range groups {
		if err := staff.CreateLink(&models.StaffGroupLink{
			GroupChatID: id, StaffChatID: staffChat, OwnerUserID: owner, GroupTitle: fmt.Sprintf("G<%d>", i),
		}); err != nil {
			t.Fatal(err)
		}
		repeatRule(t, id, newcomers.RepeatDelete)
	}
	sentTo := func(chatID int64) (texts []string) {
		for _, call := range env.client.callsFor("sendMessage") {
			if fmt.Sprint(call.Params["chat_id"]) == strconv.FormatInt(chatID, 10) {
				texts = append(texts, fmt.Sprint(call.Params["text"]))
			}
		}
		return texts
	}
	post := func(userID, chatID int64) {
		msg := env.from(userID, repeatMessage)
		msg.Chat.Id = chatID
		env.deliver(msg, false)
	}

	member := uniqueLinkOwnerID()
	post(member, groups[0])
	post(member, groups[1])
	if len(sentTo(staffChat)) != 0 {
		t.Fatal("two groups were enough")
	}
	post(member, groups[2])
	post(member, groups[3])
	alerts := sentTo(staffChat)
	if len(alerts) != 1 || !strings.Contains(alerts[0], strconv.FormatInt(member, 10)) ||
		!strings.Contains(alerts[0], "G&lt;0&gt;") || !strings.Contains(alerts[0], "G&lt;2&gt;") ||
		!strings.Contains(alerts[0], "3") || strings.Contains(alerts[0], "fortune") {
		t.Fatalf("alerts = %q", alerts)
	}
	for _, id := range groups {
		if len(sentTo(id)) != 0 {
			t.Errorf("group %d was sent %q", id, sentTo(id))
		}
	}
	if env.deleted() != 0 {
		t.Fatalf("the alert acted: deleted %d", env.deleted())
	}

	// A group with the rule off is not one of the three.
	repeatRule(t, groups[1], newcomers.RepeatOff)
	another := uniqueLinkOwnerID()
	for _, id := range groups[:3] {
		post(another, id)
	}
	if len(sentTo(staffChat)) != 1 {
		t.Fatalf("alerts = %d with the rule off in one group", len(sentTo(staffChat)))
	}
}
