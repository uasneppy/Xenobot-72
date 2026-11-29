//go:build testtools

package modules

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"gorm.io/gorm"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	dbcache "github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestStaffActionGateReadFailsClosed: when the cached Staff Group gate cannot be read
// (a database fault), a staff command typed in a Staff Group is refused with "could
// not check" instead of falling through to the per-group /ban, which would ban the
// target in the Staff Group itself (STF-07).
func TestStaffActionGateReadFailsClosed(t *testing.T) {
	env := newStaffActionEnv(t, 1)
	full := staffDispatcher(t, true)
	admin := gotgbot.User{Id: 777000, FirstName: "Telegram"}
	env.fake.setMember(env.staffChat, admin.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusCreator})

	// Nothing has read the gate yet; make sure nothing is cached either, so the read
	// meets the fault.
	dbcache.DeleteCache(dbcache.CacheKey("staff_group", env.staffChat))
	name := fmt.Sprintf("staff-test:fail-gate-reads:%d", -env.staffChat)
	if err := db.DB.Callback().Query().Before("gorm:query").Register(name, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == (models.StaffGroup{}).TableName() {
			_ = tx.AddError(errors.New("staff groups read failed"))
		}
	}); err != nil {
		t.Fatalf("register the failing read: %v", err)
	}
	t.Cleanup(func() { _ = db.DB.Callback().Query().Remove(name) })

	if err := full.ProcessUpdate(env.bot, staffCommandUpdate(902, env.staffChatObj(), admin, "/ban 4242 spam", nil), nil); err != nil {
		t.Fatalf("ProcessUpdate error = %v", err)
	}

	if bans := env.callsTo("banChatMember", env.staffChat); len(bans) != 0 {
		t.Fatalf("banChatMember calls in the Staff Group = %d, want the command refused; calls: %q",
			len(bans), normalizedCalls(env.fake.moduleBotClient, env.staffChat))
	}
	env.wantNoCard()
	var refused bool
	for _, sent := range env.fake.sentTo(env.staffChat) {
		if strings.Contains(fmt.Sprint(sent.Params["text"]), staffMarker("staff_act_abort_check_failed")) {
			refused = true
		}
	}
	if !refused {
		t.Fatalf("no staff_act_abort_check_failed reply in the Staff Group; sent: %+v", env.fake.sentTo(env.staffChat))
	}
}
