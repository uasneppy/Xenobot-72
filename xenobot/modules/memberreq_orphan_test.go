//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/memberreq"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// mreqShutdownOnNoticeClient is the Bot API fake with a shutdown that lands between the mute and
// its notice: the first sendMessage to the group cancels the jobs' root context, as
// StopMemberReqJobs does, and fails with the context's error. Every other request goes through.
type mreqShutdownOnNoticeClient struct {
	*lockdownFake

	chatID int64
	once   sync.Once
}

func (c *mreqShutdownOnNoticeClient) RequestWithContext(ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts) (json.RawMessage, error) {
	if method == "sendMessage" && staffParamInt(params, "chat_id") == c.chatID {
		cut := false
		c.once.Do(func() {
			cut = true
			memberReqRoot.mu.Lock()
			memberReqRoot.cancel()
			memberReqRoot.mu.Unlock()
		})
		if cut {
			return nil, context.Canceled
		}
	}
	return c.lockdownFake.RequestWithContext(ctx, token, method, params, opts)
}

// mreqFreshRoot gives the jobs a new, live root context, as a restart does.
func mreqFreshRoot() {
	memberReqRoot.mu.Lock()
	defer memberReqRoot.mu.Unlock()
	memberReqRoot.ctx, memberReqRoot.cancel = context.WithCancel(context.Background())
}

// mreqAgeOrphan makes the member's hold an orphan mute old enough for the recovery: no notice ID,
// confirmed punished an hour ago.
func mreqAgeOrphan(t *testing.T, env *memberReqEnv, userID int64) {
	t.Helper()
	if err := db.DB.Model(&models.ChatRequirementHold{}).Where("chat_id = ? AND user_id = ?", env.chat.Id, userID).
		Updates(map[string]any{"notice_msg_id": 0, "punished_at": time.Now().Add(-time.Hour)}).Error; err != nil {
		t.Fatalf("age the hold: %v", err)
	}
}

func TestMemberReqShutdownLeavesMuteForRecovery(t *testing.T) {
	restoreMemberReqRunner(t)
	mreqFreshRoot()
	env := newMemberReqEnv(t)
	member := env.mreqMember("Alex", "", "alex")
	env.mreqRules(map[memberreq.Rule]int{memberreq.RuleLastName: models.RequirementActionMute})
	env.fake.setChatPermsRaw(env.chat.Id, `{"can_send_messages":true,"can_pin_messages":true}`)
	env.bot.BotClient = &mreqShutdownOnNoticeClient{lockdownFake: env.fake, chatID: env.chat.Id}

	ctx, cancel := context.WithTimeout(memberReqContext(), memberReqJobTimeout)
	defer cancel()
	memberReqEnforce(ctx, env.bot, env.mreqCase(member))

	if n := len(env.calls("restrictChatMember")); n != 1 {
		t.Fatalf("restrictChatMember calls = %d, want the mute alone (no lift raced against the shutdown)", n)
	}
	hold := env.mreqHold(member.Id)
	if hold == nil || hold.PunishedAt == nil || hold.NoticeMsgID != 0 {
		t.Fatalf("hold = %+v, want punished with no notice, for the recovery", hold)
	}
	if rec := env.fake.member(env.chat.Id, member.Id); rec == nil || rec.UntilDate != hold.MuteUntil {
		t.Errorf("member = %+v, want the mute with marker %d in place", rec, hold.MuteUntil)
	}

	// The next start: a live root, and the pass once the hold is old enough.
	mreqFreshRoot()
	env.bot.BotClient = env.fake
	if n := memberReqRecoverOrphans(context.Background(), env.bot); n != 0 {
		// The hold is younger than memberReqOrphanAge: a live job elsewhere may still be posting.
		if got := env.mreqHold(member.Id); got == nil || got.PunishedAt == nil {
			t.Fatalf("a young orphan was taken: hold = %+v", got)
		}
	}
	if n := len(env.calls("restrictChatMember")); n != 1 {
		t.Fatalf("restrictChatMember calls = %d, want no lift of a hold younger than the margin", n)
	}

	mreqAgeOrphan(t, env, member.Id)
	if n := memberReqRecoverOrphans(context.Background(), env.bot); n < 1 {
		t.Fatalf("recovered %d holds, want the orphan", n)
	}
	if n := len(env.calls("restrictChatMember")); n != 2 {
		t.Fatalf("restrictChatMember calls = %d, want the mute and the recovery's lift", n)
	}
	lifted, lift := mreqRestrictPermissions(t, env, 1)
	if !lifted.CanSendMessages || staffParamInt(lift.Params, "until_date") != 0 {
		t.Errorf("lift = %+v until %d, want the group's defaults with no end date", lifted, staffParamInt(lift.Params, "until_date"))
	}
	if got := env.mreqHold(member.Id); got == nil || got.PunishedAt != nil {
		t.Errorf("hold after the recovery = %+v, want a pending backoff row", got)
	}

	memberReqRecoverOrphans(context.Background(), env.bot)
	if n := len(env.calls("restrictChatMember")); n != 2 {
		t.Errorf("restrictChatMember calls after a second pass = %d, want no second lift", n)
	}
}

func TestMemberReqRecoverOrphans(t *testing.T) {
	t.Run("a mute with a stored notice is left alone", func(t *testing.T) {
		env, c, _, _ := mreqDeliveredMute(t)
		if err := db.DB.Model(&models.ChatRequirementHold{}).Where("chat_id = ? AND user_id = ?", env.chat.Id, c.User.Id).
			Update("punished_at", time.Now().Add(-time.Hour)).Error; err != nil {
			t.Fatalf("age the hold: %v", err)
		}
		memberReqRecoverOrphans(context.Background(), env.bot)
		if n := len(env.calls("restrictChatMember")); n != 1 {
			t.Errorf("restrictChatMember calls = %d, want the mute alone", n)
		}
		if got := env.mreqHold(c.User.Id); got == nil || got.PunishedAt == nil || got.NoticeMsgID == 0 {
			t.Errorf("hold = %+v, want it punished with its notice", got)
		}
	})

	t.Run("two passes at once lift the orphan once", func(t *testing.T) {
		env, c, _, _ := mreqDeliveredMute(t)
		mreqAgeOrphan(t, env, c.User.Id)
		var wg sync.WaitGroup
		for range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				memberReqRecoverOrphans(context.Background(), env.bot)
			}()
		}
		wg.Wait()
		if n := len(env.calls("restrictChatMember")); n != 2 {
			t.Errorf("restrictChatMember calls = %d, want the mute and exactly one lift", n)
		}
		if got := env.mreqHold(c.User.Id); got == nil || got.PunishedAt != nil {
			t.Errorf("hold = %+v, want a pending backoff row", got)
		}
	})

	t.Run("a cancelled pass claims nothing", func(t *testing.T) {
		env, c, _, _ := mreqDeliveredMute(t)
		mreqAgeOrphan(t, env, c.User.Id)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if n := memberReqRecoverOrphans(ctx, env.bot); n != 0 {
			t.Errorf("recovered %d holds with a cancelled context, want none", n)
		}
		if got := env.mreqHold(c.User.Id); got == nil || got.PunishedAt == nil {
			t.Errorf("hold = %+v, want it untouched", got)
		}
	})

	t.Run("the pass is an enforcement job and starts no job while draining", func(t *testing.T) {
		restoreMemberReqRunner(t)
		mreqFreshRoot()
		env, c, _, _ := mreqDeliveredMute(t)
		mreqAgeOrphan(t, env, c.User.Id)

		memberReqDraining.Store(true)
		if memberReqRecoverAsync(env.bot) {
			t.Fatal("a pass started while draining")
		}
		memberReqDraining.Store(false)

		if !memberReqRecoverAsync(env.bot) {
			t.Fatal("the pass did not start")
		}
		select {
		case <-memberReqJobs.idleChan():
		case <-time.After(10 * time.Second):
			t.Fatal("the pass did not finish")
		}
		if got := env.mreqHold(c.User.Id); got == nil || got.PunishedAt != nil {
			t.Errorf("hold = %+v, want a pending backoff row", got)
		}
	})
}
