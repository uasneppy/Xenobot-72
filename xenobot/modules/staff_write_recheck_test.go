//go:build testtools

package modules

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// changeTargetBeforeWrite makes the target's live state in group become m right
// before the run's write in that group: the fresh link read (staffLinkStillCurrent)
// is the last step before a staff action's or an undo's write, after the read the
// verdict was made on. It changes the state once and is undone when the test ends.
func changeTargetBeforeWrite(t *testing.T, env *staffActionEnv, group int64, m staffFakeMember) {
	t.Helper()
	previous := staffLinkCurrentLookup
	var once sync.Once
	staffLinkCurrentLookup = func(groupChatID int64) (*models.StaffGroupLink, error) {
		if groupChatID == group {
			once.Do(func() { env.fake.setMember(group, staffTestTarget, m) })
		}
		return previous(groupChatID)
	}
	t.Cleanup(func() { staffLinkCurrentLookup = previous })
}

// TestStaffActionUnmuteRereadsBeforeWrite: a muted target banned between the read the
// verdict was made on and the write is not unmuted, because restrictChatMember would
// replace the ban with a restriction (STF-01).
func TestStaffActionUnmuteRereadsBeforeWrite(t *testing.T) {
	env := newStaffActionEnv(t, 2)
	g1, g2 := env.groups[0], env.groups[1]
	for _, group := range env.groups {
		env.fake.setMember(group, staffTestTarget, staffFakeMember{Status: gotgbot.ChatMemberStatusRestricted, IsMember: true})
	}
	banUntil := time.Now().Add(72 * time.Hour).Unix()
	changeTargetBeforeWrite(t, env, g1, staffFakeMember{Status: gotgbot.ChatMemberStatusKicked, UntilDate: banUntil})

	summary, _ := env.runStaffCommand("/unmute 4242")

	if calls := env.callsTo("restrictChatMember", g1); len(calls) != 0 {
		t.Fatalf("restrictChatMember calls in group A = %+v, want none for a target banned before the write", calls)
	}
	if m := wantMember(t, env.fake, g1, staffTestTarget, gotgbot.ChatMemberStatusKicked); m.UntilDate != banUntil {
		t.Fatalf("ban end = %d, want the ban left at %d", m.UntilDate, banUntil)
	}
	wantSkippedLine(t, summary, "Group A", "staff_act_skip_not_in_group")
	if calls := env.callsTo("restrictChatMember", g2); len(calls) != 1 {
		t.Fatalf("restrictChatMember calls in group B = %d, want the unmute sent", len(calls))
	}
	wantDoneLine(t, summary, "Group B")
}

// TestStaffUndoMuteRereadsBeforeWrite: the undo of a staff mute over a member lifts
// the mute with an unmute. A target banned since the undo's read is left banned, and
// the group, which never reached its write, gives the undo claim back (STF-01).
func TestStaffUndoMuteRereadsBeforeWrite(t *testing.T) {
	env := newStaffActionEnv(t, 1)
	group := env.groups[0]
	presser := env.undoPresser("Bob")
	env.fake.setMember(group, staffTestTarget, staffFakeMember{Status: gotgbot.ChatMemberStatusMember})
	msgID, action := env.ranStaffCommand("/mute 4242")
	wantMember(t, env.fake, group, staffTestTarget, gotgbot.ChatMemberStatusRestricted)
	restricts := len(env.callsTo("restrictChatMember", group))

	banUntil := time.Now().Add(72 * time.Hour).Unix()
	changeTargetBeforeWrite(t, env, group, staffFakeMember{Status: gotgbot.ChatMemberStatusKicked, UntilDate: banUntil})
	cardMsgID := env.runUndo(presser, msgID, action.ID)

	if got := len(env.callsTo("restrictChatMember", group)); got != restricts {
		t.Fatalf("the undo sent %d restrictChatMember call(s) to a target banned before its write, want none", got-restricts)
	}
	if m := wantMember(t, env.fake, group, staffTestTarget, gotgbot.ChatMemberStatusKicked); m.UntilDate != banUntil {
		t.Fatalf("ban end = %d, want the ban left at %d", m.UntilDate, banUntil)
	}
	if line := summaryLine(t, env.lastEditText(env.staffChat, cardMsgID), "Group A"); !strings.HasPrefix(line, "⏭ Group A") {
		t.Fatalf("undo line for Group A = %q, want it skipped", line)
	}
	wantUndoClaimGivenBack(t, msgID)
}

// TestStaffActionTimedBanRereadsBeforeWrite: a timed staff ban never shortens a ban a
// group admin placed between the read the verdict was made on and the write, because
// banChatMember with an end date replaces the current ban's end date (STF-02). A
// permanent staff ban needs no second read.
func TestStaffActionTimedBanRereadsBeforeWrite(t *testing.T) {
	cases := []struct {
		name  string
		until func() int64
	}{
		{name: "permanent ban placed", until: func() int64 { return 0 }},
		{name: "longer ban placed", until: func() int64 { return time.Now().Add(30 * 24 * time.Hour).Unix() }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newStaffActionEnv(t, 1)
			group := env.groups[0]
			env.fake.setMember(group, staffTestTarget, staffFakeMember{Status: gotgbot.ChatMemberStatusMember})
			banUntil := tc.until()
			changeTargetBeforeWrite(t, env, group, staffFakeMember{Status: gotgbot.ChatMemberStatusKicked, UntilDate: banUntil})

			summary, _ := env.runStaffCommand("/tban 4242 1d")

			if calls := env.callsTo("banChatMember", group); len(calls) != 0 {
				t.Fatalf("banChatMember calls = %+v, want none: the ban placed meanwhile ends later", calls)
			}
			if m := wantMember(t, env.fake, group, staffTestTarget, gotgbot.ChatMemberStatusKicked); m.UntilDate != banUntil {
				t.Fatalf("ban end = %d, want the admin's ban left at %d", m.UntilDate, banUntil)
			}
			wantSkippedLine(t, summary, "Group A", "staff_act_skip_already_banned")
		})
	}

	t.Run("lockdown lookup fails", func(t *testing.T) {
		env := newStaffActionEnv(t, 1)
		group := env.groups[0]
		env.fake.setMember(group, staffTestTarget, staffFakeMember{Status: gotgbot.ChatMemberStatusMember})
		banUntil := time.Now().Add(time.Hour).Unix()
		changeTargetBeforeWrite(t, env, group, staffFakeMember{Status: gotgbot.ChatMemberStatusKicked, UntilDate: banUntil})
		previous := staffLockdownBanLookup
		staffLockdownBanLookup = func(int64, int64, int64) (bool, error) { return false, errors.New("lockdown table unreachable") }
		t.Cleanup(func() { staffLockdownBanLookup = previous })

		summary, _ := env.runStaffCommand("/tban 4242 1d")

		if calls := env.callsTo("banChatMember", group); len(calls) != 0 {
			t.Fatalf("banChatMember calls = %+v, want none when the lockdown lookup failed", calls)
		}
		wantFailedLine(t, summary, "Group A", "staff_act_fail_internal")
	})

	t.Run("permanent staff ban reads once", func(t *testing.T) {
		env := newStaffActionEnv(t, 1)
		group := env.groups[0]
		env.fake.setMember(group, staffTestTarget, staffFakeMember{Status: gotgbot.ChatMemberStatusMember})

		summary, _ := env.runStaffCommand("/ban 4242")

		if got := env.memberLookups(group, staffTestTarget); got != 1 {
			t.Fatalf("target lookups = %d, want 1: a permanent ban shortens nothing", got)
		}
		wantDoneLine(t, summary, "Group A")
	})
}

// TestStaffUndoRereadsBeforeWrite: an undo acts only on exactly the state the staff
// action left (D-04), and that is checked again right before its write. A ban a group
// admin placed between the undo's read and its write is never lifted, shortened or
// replaced by a restriction, and the group, which did not reach its write, gives the
// undo claim back (STF-03).
func TestStaffUndoRereadsBeforeWrite(t *testing.T) {
	cases := []struct {
		name    string
		command string
		prior   func() staffFakeMember
	}{
		// The undo would unban with only_if_banned, lifting the admin's ban.
		{name: "unban over a member", command: "/ban 4242", prior: func() staffFakeMember {
			return staffFakeMember{Status: gotgbot.ChatMemberStatusMember}
		}},
		// The undo would re-ban with the prior 2 hours, shortening the admin's ban.
		{name: "re-ban of a shorter ban", command: "/tban 4242 1d", prior: func() staffFakeMember {
			return staffFakeMember{Status: gotgbot.ChatMemberStatusKicked, UntilDate: time.Now().Add(2 * time.Hour).Unix()}
		}},
		// The undo would restore the prior restriction over the admin's ban.
		{name: "restore of a restriction", command: "/ban 4242", prior: func() staffFakeMember {
			perms := restrictedPerms(func(p *gotgbot.ChatPermissions) { p.CanSendMessages = true })
			return staffFakeMember{
				Status: gotgbot.ChatMemberStatusRestricted, IsMember: true, CanSendMessages: true,
				UntilDate: time.Now().Add(time.Hour).Unix(), Perms: &perms,
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newStaffActionEnv(t, 1)
			group := env.groups[0]
			presser := env.undoPresser("Bob")
			env.fake.setMember(group, staffTestTarget, tc.prior())
			msgID, action := env.ranStaffCommand(tc.command)
			wantMember(t, env.fake, group, staffTestTarget, gotgbot.ChatMemberStatusKicked)
			before := env.writeCounts(group)

			// The admin's own ban ends on a date the staff action never sent.
			adminUntil := time.Now().Add(30 * 24 * time.Hour).Unix()
			changeTargetBeforeWrite(t, env, group, staffFakeMember{Status: gotgbot.ChatMemberStatusKicked, UntilDate: adminUntil})
			cardMsgID := env.runUndo(presser, msgID, action.ID)

			if after := env.writeCounts(group); after[group] != before[group] {
				t.Fatalf("the undo sent %d write call(s) after the admin's ban, want none", after[group]-before[group])
			}
			if m := wantMember(t, env.fake, group, staffTestTarget, gotgbot.ChatMemberStatusKicked); m.UntilDate != adminUntil {
				t.Fatalf("ban end = %d, want the admin's ban left at %d", m.UntilDate, adminUntil)
			}
			wantUndoLine(t, env.lastEditText(env.staffChat, cardMsgID), "Group A", "⏭ Group A", "staff_undo_skip_changed_since")
			wantUndoClaimGivenBack(t, msgID)
		})
	}
}
