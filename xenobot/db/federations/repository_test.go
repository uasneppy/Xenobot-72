package federations

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

func TestFederationLifecycle(t *testing.T) {
	if db.DB == nil {
		t.Fatal("test database was not initialized")
	}
	ownerID := time.Now().UnixNano()
	t.Cleanup(func() {
		if fed := GetFedByOwner(ownerID); fed != nil {
			_ = DeleteFederation(fed.FedID)
		}
		_ = db.DB.Where("user_id = ?", ownerID).Delete(&models.User{}).Error
	})

	fed, err := CreateFederation(ownerID, "  Test Fed  ")
	if err != nil {
		t.Fatalf("CreateFederation: %v", err)
	}
	if fed.Name != "Test Fed" {
		t.Fatalf("name = %q, want trimmed", fed.Name)
	}
	if GetFed(fed.FedID) == nil {
		t.Fatal("GetFed returned nil")
	}
	if got := GetFedByOwner(ownerID); got == nil || got.FedID != fed.FedID {
		t.Fatal("GetFedByOwner mismatch")
	}
	if _, err := CreateFederation(ownerID, "other"); !errors.Is(err, ErrAlreadyOwnsFed) {
		t.Fatalf("second federation for same owner should fail: %v", err)
	}

	renamed, err := RenameFederation(ownerID, "Renamed")
	if err != nil || renamed.Name != "Renamed" {
		t.Fatalf("RenameFederation: %v name=%q", err, renamed.Name)
	}

	chatID := -time.Now().UnixNano()
	if err := chats.EnsureChatInDb(chatID, "fed chat"); err != nil {
		t.Fatalf("EnsureChatInDb: %v", err)
	}
	t.Cleanup(func() {
		_ = db.DB.Where("chat_id = ?", chatID).Delete(&models.Chat{}).Error
	})
	if err := JoinFed(chatID, "fed chat", fed.FedID); err != nil {
		t.Fatalf("JoinFed: %v", err)
	}
	if GetChatFed(chatID) == nil {
		t.Fatal("GetChatFed nil after join")
	}
	if err := SetQuietFed(chatID, true); err != nil {
		t.Fatalf("SetQuietFed: %v", err)
	}
	if !GetChatFed(chatID).Quiet {
		t.Fatal("quiet not persisted")
	}

	other := time.Now().UnixNano() + 1
	if err := PromoteFedAdmin(fed.FedID, other); err != nil {
		t.Fatalf("PromoteFedAdmin: %v", err)
	}
	if !IsFedAdmin(fed.FedID, other) {
		t.Fatal("promoted user is not admin")
	}

	ban, created, err := Fban(fed.FedID, other+5, ownerID, "spam")
	if err != nil || !created || ban.Reason != "spam" {
		t.Fatalf("Fban: created=%v err=%v ban=%+v", created, err, ban)
	}
	found, source, _ := FindBanInFedTree(fed.FedID, other+5)
	if found == nil || source != fed.FedID {
		t.Fatalf("FindBanInFedTree = %+v %s", found, source)
	}
	if _, err := Unfban(fed.FedID, other+5); err != nil {
		t.Fatalf("Unfban: %v", err)
	}
	if GetFedBan(fed.FedID, other+5) != nil {
		t.Fatal("ban still present after unfban")
	}

	if err := LeaveFed(chatID); err != nil {
		t.Fatalf("LeaveFed: %v", err)
	}
	if GetChatFed(chatID) != nil {
		t.Fatal("membership remained after leave")
	}
	if err := DeleteFederation(fed.FedID); err != nil {
		t.Fatalf("DeleteFederation: %v", err)
	}
	if GetFed(fed.FedID) != nil {
		t.Fatal("federation survived delete")
	}
}

func TestFederationSubscriptions(t *testing.T) {
	if db.DB == nil {
		t.Fatal("test database was not initialized")
	}
	ownerA := time.Now().UnixNano()
	ownerB := ownerA + 1
	a, err := CreateFederation(ownerA, "A")
	if err != nil {
		t.Fatalf("create A: %v", err)
	}
	b, err := CreateFederation(ownerB, "B")
	if err != nil {
		t.Fatalf("create B: %v", err)
	}
	t.Cleanup(func() {
		_ = DeleteFederation(a.FedID)
		_ = DeleteFederation(b.FedID)
	})
	if err := SubscribeFed(a.FedID, b.FedID); err != nil {
		t.Fatalf("SubscribeFed: %v", err)
	}
	if err := SubscribeFed(a.FedID, a.FedID); err == nil {
		t.Fatal("self-subscribe should fail")
	}
	if _, _, err := Fban(b.FedID, 4242, ownerB, "from B"); err != nil {
		t.Fatalf("Fban B: %v", err)
	}
	found, source, _ := FindBanInFedTree(a.FedID, 4242)
	if found == nil || source != b.FedID {
		t.Fatalf("expected subscribed ban from B, got %+v %s", found, source)
	}
	if err := UnsubscribeFed(a.FedID, b.FedID); err != nil {
		t.Fatalf("UnsubscribeFed: %v", err)
	}
	found, _, _ = FindBanInFedTree(a.FedID, 4242)
	if found != nil {
		t.Fatal("ban still visible after unsubscribe")
	}
}

func TestFederationAdminFlagsAndImport(t *testing.T) {
	if db.DB == nil {
		t.Fatal("test database was not initialized")
	}
	ownerID := time.Now().UnixNano() + 50
	adminID := ownerID + 1
	memberID := ownerID + 2
	fed, err := CreateFederation(ownerID, "Admin Flags Fed")
	if err != nil {
		t.Fatalf("CreateFederation: %v", err)
	}
	t.Cleanup(func() { _ = DeleteFederation(fed.FedID) })

	if err := PromoteFedAdmin(fed.FedID, ownerID); err == nil {
		t.Fatal("promoting the owner should fail")
	}
	if err := PromoteFedAdmin(fed.FedID, adminID); err != nil {
		t.Fatalf("PromoteFedAdmin: %v", err)
	}
	if err := PromoteFedAdmin(fed.FedID, adminID); err == nil {
		t.Fatal("second promote should fail")
	}
	listed := ListFedsForAdmin(adminID)
	if len(listed) != 1 || listed[0].FedID != fed.FedID {
		t.Fatalf("ListFedsForAdmin = %+v", listed)
	}
	owned := ListFedsForAdmin(ownerID)
	if len(owned) != 1 || owned[0].FedID != fed.FedID {
		t.Fatalf("owner ListFedsForAdmin = %+v", owned)
	}

	if err := SetRequireReason(fed.FedID, true); err != nil {
		t.Fatalf("SetRequireReason: %v", err)
	}
	if err := SetNotifyOwner(fed.FedID, false); err != nil {
		t.Fatalf("SetNotifyOwner: %v", err)
	}
	if err := SetFedLogChat(fed.FedID, -100123); err != nil {
		t.Fatalf("SetFedLogChat: %v", err)
	}
	updated := GetFed(fed.FedID)
	if updated == nil || !updated.RequireReason || updated.NotifyOwner || updated.LogChatID != -100123 {
		t.Fatalf("updated flags = %+v", updated)
	}
	if err := SetFedLogChat(fed.FedID, 0); err != nil {
		t.Fatalf("clear SetFedLogChat: %v", err)
	}
	if GetFed(fed.FedID).LogChatID != 0 {
		t.Fatal("log chat id not cleared")
	}

	written, err := ImportBans(fed.FedID, []models.FederationBan{
		{UserID: memberID, Reason: "import"},
		{UserID: 0, Reason: "skip"},
	})
	if err != nil || written != 1 {
		t.Fatalf("ImportBans written=%d err=%v", written, err)
	}
	if CountFedBans(fed.FedID) != 1 {
		t.Fatalf("CountFedBans = %d", CountFedBans(fed.FedID))
	}
	bans, err := ListFedBans(fed.FedID)
	if err != nil || len(bans) != 1 || bans[0].UserID != memberID {
		t.Fatalf("ListFedBans = %+v err=%v", bans, err)
	}
	userBans, err := ListUserFedBans(memberID)
	if err != nil || len(userBans) != 1 {
		t.Fatalf("ListUserFedBans = %+v err=%v", userBans, err)
	}

	if err := DemoteFedAdmin(fed.FedID, adminID); err != nil {
		t.Fatalf("DemoteFedAdmin: %v", err)
	}
	if IsFedAdmin(fed.FedID, adminID) {
		t.Fatal("demoted admin still has access")
	}
	if err := DemoteFedAdmin(fed.FedID, adminID); err == nil {
		t.Fatal("demoting a missing admin should fail")
	}
}

// importTestUsers is how many users of the block starting at base have a row.
func importTestUsers(t *testing.T, base int64, span int) int64 {
	t.Helper()
	var count int64
	if err := db.DB.Model(&models.User{}).
		Where("user_id >= ? AND user_id < ?", base, base+int64(span)).
		Count(&count).Error; err != nil {
		t.Fatalf("count users: %v", err)
	}
	return count
}

// TestImportBansWritesInBatchesAndKeepsTheLastRow holds the shape of an import (review B11): a
// list longer than two batches lands whole in one call, rows without a usable ID are left out,
// a user named twice keeps the last row, a ban that already existed takes the imported reason,
// and a ban read as missing before the import is found after it.
func TestImportBansWritesInBatchesAndKeepsTheLastRow(t *testing.T) {
	if db.DB == nil {
		t.Fatal("test database was not initialized")
	}
	base := time.Now().UnixNano()
	const users = 2*importBatchSize + 203
	ownerID := base + users + 10
	fed, err := CreateFederation(ownerID, "Import Batch Fed")
	if err != nil {
		t.Fatalf("CreateFederation: %v", err)
	}
	t.Cleanup(func() {
		_ = DeleteFederation(fed.FedID)
		_ = db.DB.Where("user_id >= ? AND user_id <= ?", base, ownerID).Delete(&models.User{}).Error
	})

	if _, _, err := Fban(fed.FedID, base+1, ownerID, "old reason"); err != nil {
		t.Fatalf("Fban: %v", err)
	}
	if GetFedBan(fed.FedID, base+2) != nil {
		t.Fatal("a user nobody banned reads as banned")
	}

	bans := make([]models.FederationBan, 0, users+3)
	for i := users - 1; i >= 0; i-- {
		bans = append(bans, models.FederationBan{UserID: base + int64(i), Reason: " imported ", BannedBy: ownerID})
	}
	bans = append(bans,
		models.FederationBan{UserID: 0, Reason: "no id"},
		models.FederationBan{UserID: -5, Reason: "negative id"},
		models.FederationBan{UserID: base, Reason: "named again", BannedBy: ownerID},
	)
	written, err := ImportBans(fed.FedID, bans)
	if err != nil || written != users {
		t.Fatalf("ImportBans wrote %d rows, err %v; want %d and no error", written, err, users)
	}
	if got := CountFedBans(fed.FedID); got != users {
		t.Fatalf("the federation holds %d bans, want %d", got, users)
	}
	if got := importTestUsers(t, base, users); got != users {
		t.Fatalf("%d of the %d banned users have a users row", got, users)
	}
	for userID, want := range map[int64]string{
		base:             "named again",
		base + 1:         "imported",
		base + 2:         "imported",
		base + users - 1: "imported",
	} {
		ban := GetFedBan(fed.FedID, userID)
		if ban == nil || ban.Reason != want || ban.BannedBy != ownerID {
			t.Errorf("ban of user base+%d = %+v, want reason %q by the owner", userID-base, ban, want)
		}
	}
}

// TestImportBansRefusesOverTheCapBeforeAnyWrite holds the row cap (review B11): one ban over
// MaxImportBans returns ErrImportTooLarge with nothing written, and a longer list that names
// no more users than the cap is still taken, because the cap counts what would be written.
func TestImportBansRefusesOverTheCapBeforeAnyWrite(t *testing.T) {
	if db.DB == nil {
		t.Fatal("test database was not initialized")
	}
	base := time.Now().UnixNano()
	const span = MaxImportBans + 1
	ownerID := base + span + 10
	fed, err := CreateFederation(ownerID, "Import Cap Fed")
	if err != nil {
		t.Fatalf("CreateFederation: %v", err)
	}
	t.Cleanup(func() {
		_ = DeleteFederation(fed.FedID)
		_ = db.DB.Where("user_id >= ? AND user_id <= ?", base, ownerID).Delete(&models.User{}).Error
	})

	over := make([]models.FederationBan, span)
	repeats := make([]models.FederationBan, span)
	for i := range over {
		over[i] = models.FederationBan{UserID: base + int64(i), BannedBy: ownerID}
		repeats[i] = models.FederationBan{UserID: base + int64(i%3), BannedBy: ownerID}
	}
	if got := len(importRows(over)); got != span {
		t.Fatalf("importRows kept %d of %d different users", got, span)
	}
	written, err := ImportBans(fed.FedID, over)
	if !errors.Is(err, ErrImportTooLarge) || written != 0 {
		t.Fatalf("ImportBans over the cap wrote %d rows, err %v; want 0 and ErrImportTooLarge", written, err)
	}
	if got := CountFedBans(fed.FedID); got != 0 {
		t.Fatalf("a refused import left %d bans", got)
	}
	if got := importTestUsers(t, base, span); got != 0 {
		t.Fatalf("a refused import left %d users rows", got)
	}

	written, err = ImportBans(fed.FedID, repeats)
	if err != nil || written != 3 {
		t.Fatalf("ImportBans of %d rows naming 3 users wrote %d, err %v", span, written, err)
	}
}

// TestImportBansIsAllOrNothing holds the atomic import (review B11): when the second batch of
// bans fails, the first batch and the users rows written for the import are rolled back.
func TestImportBansIsAllOrNothing(t *testing.T) {
	if db.DB == nil {
		t.Fatal("test database was not initialized")
	}
	base := time.Now().UnixNano()
	const users = importBatchSize + 7
	ownerID := base + users + 10
	fed, err := CreateFederation(ownerID, "Import Atomic Fed")
	if err != nil {
		t.Fatalf("CreateFederation: %v", err)
	}
	t.Cleanup(func() {
		_ = DeleteFederation(fed.FedID)
		_ = db.DB.Where("user_id >= ? AND user_id <= ?", base, ownerID).Delete(&models.User{}).Error
	})

	banInserts := 0
	name := fmt.Sprintf("fed-test:fail-second-ban-batch:%d", base)
	if err := db.DB.Callback().Create().Before("gorm:create").Register(name, func(tx *gorm.DB) {
		if tx.Statement == nil || tx.Statement.Table != (models.FederationBan{}).TableName() {
			return
		}
		banInserts++
		if banInserts == 2 {
			_ = tx.AddError(errors.New("second batch failed"))
		}
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}
	removed := false
	remove := func() {
		if removed {
			return
		}
		removed = true
		if err := db.DB.Callback().Create().Remove(name); err != nil {
			t.Errorf("remove callback: %v", err)
		}
	}
	t.Cleanup(remove)

	bans := make([]models.FederationBan, users)
	for i := range bans {
		bans[i] = models.FederationBan{UserID: base + int64(i), Reason: "atomic", BannedBy: ownerID}
	}
	written, err := ImportBans(fed.FedID, bans)
	if err == nil || written != 0 {
		t.Fatalf("ImportBans with a failing second batch wrote %d rows, err %v; want 0 and an error", written, err)
	}
	if banInserts != 2 {
		t.Fatalf("the import ran %d ban inserts before failing, want 2 (one per batch)", banInserts)
	}
	if got := CountFedBans(fed.FedID); got != 0 {
		t.Fatalf("a failed import left %d bans", got)
	}
	if got := importTestUsers(t, base, users); got != 0 {
		t.Fatalf("a failed import left %d users rows", got)
	}

	remove()
	written, err = ImportBans(fed.FedID, bans)
	if err != nil || written != users {
		t.Fatalf("the same import after the fault wrote %d rows, err %v; want %d", written, err, users)
	}
}

func TestFederationChatMembershipHelpers(t *testing.T) {
	if db.DB == nil {
		t.Fatal("test database was not initialized")
	}
	ownerID := time.Now().UnixNano() + 90
	memberID := ownerID + 3
	fed, err := CreateFederation(ownerID, "Chat Helpers Fed")
	if err != nil {
		t.Fatalf("CreateFederation: %v", err)
	}
	t.Cleanup(func() { _ = DeleteFederation(fed.FedID) })

	chatID := -time.Now().UnixNano()
	if err := chats.EnsureChatInDb(chatID, "member chat"); err != nil {
		t.Fatalf("EnsureChatInDb: %v", err)
	}
	t.Cleanup(func() {
		_ = db.DB.Where("chat_id = ?", chatID).Delete(&models.Chat{}).Error
	})
	if err := db.DB.Model(&models.Chat{}).Where("chat_id = ?", chatID).
		Update("users", models.Int64Array{memberID}).Error; err != nil {
		t.Fatalf("set users: %v", err)
	}
	if err := JoinFed(chatID, "member chat", fed.FedID); err != nil {
		t.Fatalf("JoinFed: %v", err)
	}
	if CountFedChats(fed.FedID) != 1 {
		t.Fatalf("CountFedChats = %d", CountFedChats(fed.FedID))
	}
	ids, err := ListFedChatIDs(fed.FedID)
	if err != nil || len(ids) != 1 || ids[0] != chatID {
		t.Fatalf("ListFedChatIDs = %v err=%v", ids, err)
	}
	if found := ChatsContainingUser(memberID, ids); len(found) != 1 || found[0] != chatID {
		t.Fatalf("ChatsContainingUser = %v", found)
	}
	if found := ChatsContainingUser(memberID+99, ids); len(found) != 0 {
		t.Fatalf("unexpected membership %v", found)
	}
	if ChatsContainingUser(memberID, nil) != nil {
		t.Fatal("empty chat list should return nil")
	}

	otherOwner := ownerID + 10
	other, err := CreateFederation(otherOwner, "Other Fed")
	if err != nil {
		t.Fatalf("CreateFederation other: %v", err)
	}
	t.Cleanup(func() { _ = DeleteFederation(other.FedID) })
	if err := JoinFed(chatID, "member chat", other.FedID); !errors.Is(err, ErrAlreadyJoined) {
		t.Fatalf("joining a second federation should fail: %v", err)
	}
	if err := JoinFed(chatID, "member chat", fed.FedID); err != nil {
		t.Fatalf("idempotent JoinFed: %v", err)
	}

	longName := strings.Repeat("n", 80)
	renamed, err := RenameFederation(ownerID, longName)
	if err != nil || len(renamed.Name) != 64 {
		t.Fatalf("long rename name=%q err=%v", renamed.Name, err)
	}
}

func TestGetChatFedAndBanNegativeCache(t *testing.T) {
	if db.DB == nil {
		t.Fatal("test database was not initialized")
	}
	chatID := -time.Now().UnixNano()
	if GetChatFed(chatID) != nil {
		t.Fatal("missing chat membership should be nil")
	}
	if GetChatFed(chatID) != nil {
		t.Fatal("negative-cached chat membership should stay nil")
	}

	ownerID := time.Now().UnixNano()
	fed, err := CreateFederation(ownerID, "cache fed")
	if err != nil {
		t.Fatalf("CreateFederation: %v", err)
	}
	t.Cleanup(func() {
		_ = DeleteFederation(fed.FedID)
		_ = db.DB.Where("user_id = ?", ownerID).Delete(&models.User{}).Error
	})
	missingUser := ownerID + 99
	if GetFedBan(fed.FedID, missingUser) != nil {
		t.Fatal("missing ban should be nil")
	}
	if GetFedBan(fed.FedID, missingUser) != nil {
		t.Fatal("negative-cached ban should stay nil")
	}
	if found, _, _ := FindBanInFedTree(fed.FedID, missingUser); found != nil {
		t.Fatal("FindBanInFedTree should miss after negative cache")
	}
}

func TestDeleteFederationInvalidatesBanAndSubscriberCaches(t *testing.T) {
	if db.DB == nil {
		t.Fatal("test database was not initialized")
	}
	ownerA := time.Now().UnixNano()
	ownerB := ownerA + 1
	a, err := CreateFederation(ownerA, "delete-src")
	if err != nil {
		t.Fatalf("CreateFederation A: %v", err)
	}
	b, err := CreateFederation(ownerB, "delete-sub")
	if err != nil {
		t.Fatalf("CreateFederation B: %v", err)
	}
	t.Cleanup(func() {
		_ = DeleteFederation(a.FedID)
		_ = DeleteFederation(b.FedID)
		_ = db.DB.Where("user_id IN ?", []int64{ownerA, ownerB}).Delete(&models.User{}).Error
	})

	bannedUser := ownerA + 50
	if _, _, err := Fban(a.FedID, bannedUser, ownerA, "cached"); err != nil {
		t.Fatalf("Fban: %v", err)
	}
	if GetFedBan(a.FedID, bannedUser) == nil {
		t.Fatal("expected ban to be readable before delete")
	}
	if err := SubscribeFed(b.FedID, a.FedID); err != nil {
		t.Fatalf("SubscribeFed: %v", err)
	}
	subs := ListSubscribedFedIDs(b.FedID)
	if len(subs) != 1 || subs[0] != a.FedID {
		t.Fatalf("ListSubscribedFedIDs = %v, want [%s]", subs, a.FedID)
	}

	if err := DeleteFederation(a.FedID); err != nil {
		t.Fatalf("DeleteFederation: %v", err)
	}
	if GetFedBan(a.FedID, bannedUser) != nil {
		t.Fatal("cached ban survived DeleteFederation")
	}
	if found, _, _ := FindBanInFedTree(b.FedID, bannedUser); found != nil {
		t.Fatal("subscriber still sees deleted federation ban")
	}
	if got := ListSubscribedFedIDs(b.FedID); len(got) != 0 {
		t.Fatalf("subscriber fed_subs cache = %v, want empty after target delete", got)
	}
}

func TestLoadFederationStats(t *testing.T) {
	if db.DB == nil {
		t.Fatal("test database was not initialized")
	}

	feds, chats, admins, bans, subs := LoadFederationStats()
	if feds < 0 || chats < 0 || admins < 0 || bans < 0 || subs < 0 {
		t.Fatalf("LoadFederationStats() = (%d, %d, %d, %d, %d), want all >= 0",
			feds, chats, admins, bans, subs)
	}
}

func TestFederationNameTruncatesByRunes(t *testing.T) {
	ownerID := time.Now().UnixNano()
	t.Cleanup(func() {
		if fed := GetFedByOwner(ownerID); fed != nil {
			_ = DeleteFederation(fed.FedID)
		}
		_ = db.DB.Where("user_id = ?", ownerID).Delete(&models.User{}).Error
	})
	wantName := func(what, got string, runes int) {
		t.Helper()
		if !utf8.ValidString(got) || utf8.RuneCountInString(got) != runes {
			t.Fatalf("%s name = %q (%d runes, valid UTF-8 %v), want %d runes of valid UTF-8",
				what, got, utf8.RuneCountInString(got), utf8.ValidString(got), runes)
		}
	}

	fed, err := CreateFederation(ownerID, strings.Repeat("Ж", 70))
	if err != nil {
		t.Fatalf("CreateFederation: %v", err)
	}
	wantName("created", fed.Name, 64)

	renamed, err := RenameFederation(ownerID, "  "+strings.Repeat("Ю", 40)+"  ")
	if err != nil {
		t.Fatalf("RenameFederation: %v", err)
	}
	if renamed.Name != strings.Repeat("Ю", 40) {
		t.Fatalf("renamed name = %q, want 40 letters kept whole and trimmed", renamed.Name)
	}

	renamed, err = RenameFederation(ownerID, strings.Repeat("Я", 70))
	if err != nil {
		t.Fatalf("RenameFederation(70 letters): %v", err)
	}
	wantName("renamed", renamed.Name, 64)

	renamed, err = RenameFederation(ownerID, strings.Repeat("a", 70))
	if err != nil {
		t.Fatalf("RenameFederation(ascii): %v", err)
	}
	if renamed.Name != strings.Repeat("a", 64) {
		t.Fatalf("ascii name = %q, want 64 letters", renamed.Name)
	}
}
