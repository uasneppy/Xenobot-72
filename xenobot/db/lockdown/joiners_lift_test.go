//go:build testtools

package lockdown

import (
	"testing"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

func TestCancelPendingAndListJoinersInState(t *testing.T) {
	chat := uniqueLockdownChatID(t)
	other := uniqueLockdownChatID(t)
	cleanupLockdowns(t, chat, other)
	ld := mustStart(t, chat)
	otherLd := mustStart(t, other)

	first := mustRecord(t, newJoinRecord(ld, 901))
	second := mustRecord(t, newJoinRecord(ld, 902))
	bannedRec := newJoinRecord(ld, 903)
	bannedRec.State = models.JoinerStateBanned
	banned := mustRecord(t, bannedRec)
	foreign := mustRecord(t, newJoinRecord(otherLd, 904))

	cancelled, err := CancelPending(ld.ID)
	if err != nil || cancelled != 2 {
		t.Fatalf("CancelPending = %d, %v, want 2, nil", cancelled, err)
	}
	for _, id := range []uint{first.ID, second.ID} {
		if row := readJoiner(t, id); row.State != models.JoinerStateCancelled {
			t.Errorf("joiner %d state = %q, want cancelled", id, row.State)
		}
	}
	if row := readJoiner(t, banned.ID); row.State != models.JoinerStateBanned {
		t.Errorf("banned joiner state = %q, want untouched", row.State)
	}
	if row := readJoiner(t, foreign.ID); row.State != models.JoinerStatePending {
		t.Errorf("another lockdown's pending joiner state = %q, want untouched", row.State)
	}
	if again, err := CancelPending(ld.ID); err != nil || again != 0 {
		t.Errorf("second CancelPending = %d, %v, want 0, nil", again, err)
	}

	moreRec := newJoinRecord(ld, 905)
	moreRec.State = models.JoinerStateBanned
	third := mustRecord(t, moreRec)
	rows, err := ListJoinersInState(ld.ID, models.JoinerStateBanned, 10)
	if err != nil || len(rows) != 2 || rows[0].ID != banned.ID || rows[1].ID != third.ID {
		t.Errorf("ListJoinersInState = %+v, %v, want the two banned rows, oldest first", rows, err)
	}
	limited, err := ListJoinersInState(ld.ID, models.JoinerStateBanned, 1)
	if err != nil || len(limited) != 1 || limited[0].ID != banned.ID {
		t.Errorf("ListJoinersInState(limit 1) = %+v, %v, want the oldest row only", limited, err)
	}
}

func TestListLiftingFresh(t *testing.T) {
	chatA := uniqueLockdownChatID(t)
	chatB := uniqueLockdownChatID(t)
	cleanupLockdowns(t, chatA, chatB)
	lifting := mustStart(t, chatA)
	mustStart(t, chatB)
	if won, err := BeginLift(lifting.ID, 1, "Admin", false); err != nil || !won {
		t.Fatalf("BeginLift = %v, %v", won, err)
	}

	rows, err := ListLiftingFresh()
	if err != nil {
		t.Fatalf("ListLiftingFresh error = %v", err)
	}
	var ours []uint
	for _, row := range rows {
		if row.ChatID == chatA || row.ChatID == chatB {
			ours = append(ours, row.ID)
		}
	}
	if len(ours) != 1 || ours[0] != lifting.ID {
		t.Errorf("lifting lockdowns of our chats = %v, want only [%d]: an active lockdown is not lifting", ours, lifting.ID)
	}
}

func TestCountJoinersWithDetail(t *testing.T) {
	chat := uniqueLockdownChatID(t)
	other := uniqueLockdownChatID(t)
	cleanupLockdowns(t, chat, other)
	ld := mustStart(t, chat)
	otherLd := mustStart(t, other)

	record := func(target *models.ChatLockdown, userID int64, state, detail string) {
		rec := newJoinRecord(target, userID)
		rec.State = state
		row := mustRecord(t, rec)
		if err := db.DB.Model(&models.LockdownJoiner{}).Where("id = ?", row.ID).UpdateColumn("detail", detail).Error; err != nil {
			t.Fatalf("set detail of joiner %d: %v", row.ID, err)
		}
	}
	record(ld, 911, models.JoinerStateKept, models.JoinerDetailBanExpired)
	record(ld, 912, models.JoinerStateKept, models.JoinerDetailBanExpired)
	record(ld, 913, models.JoinerStateKept, "")
	record(ld, 914, models.JoinerStateUnbanFailed, models.JoinerDetailBanExpired)
	record(otherLd, 915, models.JoinerStateKept, models.JoinerDetailBanExpired)

	got, err := CountJoinersWithDetail(ld.ID, models.JoinerStateKept, models.JoinerDetailBanExpired)
	if err != nil || got != 2 {
		t.Errorf("CountJoinersWithDetail = %d, %v, want 2, nil: only this lockdown's kept rows with that detail", got, err)
	}
	if none, err := CountJoinersWithDetail(ld.ID, models.JoinerStateBanned, models.JoinerDetailBanExpired); err != nil || none != 0 {
		t.Errorf("CountJoinersWithDetail for another state = %d, %v, want 0, nil", none, err)
	}
}

// TestFinishLiftWaitsForBanFailed proves a lift never finishes past a ban_failed row
// that is not a join request (LKR-02): such a row can be written after the lift cycle
// ran RouteUncertainBans, and its ban may have landed, so the lift waits for the next
// cycle to route it to the live-checked unban. A join request's decline_failed row,
// and a ban_failed join request row that the route never moves, do not hold it open.
func TestFinishLiftWaitsForBanFailed(t *testing.T) {
	chat := uniqueLockdownChatID(t)
	cleanupLockdowns(t, chat)
	ld := mustStart(t, chat)

	failedRec := newJoinRecord(ld, 921)
	failedRec.State = models.JoinerStateBanFailed
	failed := mustRecord(t, failedRec)
	requestRec := newJoinRecord(ld, 922)
	requestRec.Path = models.JoinPathRequest
	requestRec.State = models.JoinerStateBanFailed
	mustRecord(t, requestRec)
	declineRec := newJoinRecord(ld, 923)
	declineRec.Path = models.JoinPathRequest
	declineRec.State = models.JoinerStateDeclineFailed
	mustRecord(t, declineRec)

	if won, err := BeginLift(ld.ID, 1, "Admin", false); err != nil || !won {
		t.Fatalf("BeginLift = %v, %v", won, err)
	}
	if done, err := FinishLift(ld.ID); err != nil || done {
		t.Fatalf("FinishLift with a ban_failed row = %v, %v, want false, nil", done, err)
	}

	if routed, err := RouteUncertainBans(ld.ID); err != nil || routed != 1 {
		t.Fatalf("RouteUncertainBans = %d, %v, want 1, nil", routed, err)
	}
	if row := readJoiner(t, failed.ID); row.State != models.JoinerStateBanned {
		t.Fatalf("routed row state = %q, want banned", row.State)
	}
	if err := db.DB.Model(&models.LockdownJoiner{}).Where("id = ?", failed.ID).
		UpdateColumn("state", models.JoinerStateUnbanned).Error; err != nil {
		t.Fatalf("finish the unban of joiner %d: %v", failed.ID, err)
	}
	if done, err := FinishLift(ld.ID); err != nil || !done {
		t.Fatalf("FinishLift once the row was unbanned = %v, %v, want true, nil", done, err)
	}
}
