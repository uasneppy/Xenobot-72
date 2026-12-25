package modules

import (
	"errors"
	"fmt"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/stretchr/testify/require"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/federations"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// fedForRecords is a federation and a user nobody has banned, removed when the test ends.
func fedForRecords(t *testing.T, name string) (*models.Federation, int64) {
	t.Helper()
	fed, err := federations.CreateFederation(uniquePositiveUserID(), name)
	require.NoError(t, err)
	t.Cleanup(func() { _ = federations.DeleteFederation(fed.FedID) })
	target := uniquePositiveUserID()
	t.Cleanup(func() { db.DB.Where("user_id IN ?", []int64{fed.OwnerID, target}).Delete(&models.User{}) })
	return fed, target
}

// recordedChats returns the chats the federation's record says it banned the user in.
func recordedChats(t *testing.T, fedID string, userID int64) []int64 {
	t.Helper()
	chats, err := federations.ListBanChats(fedID, userID)
	require.NoError(t, err)
	return chats
}

func bansOfUser(client *moduleBotClient, userID int64) []string {
	var out []string
	for _, call := range client.callsFor("banChatMember") {
		if fmt.Sprint(call.Params["user_id"]) == fmt.Sprint(userID) {
			out = append(out, fmt.Sprint(call.Params["chat_id"]))
		}
	}
	return out
}

func unbannedChats(client *moduleBotClient, userID int64) []string {
	var out []string
	for _, call := range unbansOf(client, userID) {
		out = append(out, fmt.Sprint(call.Params["chat_id"]))
	}
	return out
}

func fban(t *testing.T, fedID string, userID int64) {
	t.Helper()
	_, _, err := federations.Fban(fedID, userID, userID+1, "spam")
	require.NoError(t, err)
}

// unfban removes the ban and runs the fan-out as /unfban does, without the queue.
func unfban(t *testing.T, bot *gotgbot.Bot, fedID string, userID int64) {
	t.Helper()
	tracked, err := federations.Unfban(fedID, userID)
	require.NoError(t, err)
	applyActiveUnfban(bot, fedID, userID, tracked, nil)
}

func TestUnfbanLiftsOnlyTheBansTheFederationPlaced(t *testing.T) {
	client := newChatMemberClient()
	bot := client.bot()
	fed, target := fedForRecords(t, "Record Fed")
	open := fedChatWithUsers(t, fed.FedID, target)
	own := fedChatWithUsers(t, fed.FedID, target)
	client.set(own, target, "kicked", "")
	fban(t, fed.FedID, target)

	took := []int64{}
	failed, _ := applyActiveFban(bot, fed.FedID, target, func(chatID int64) { took = append(took, chatID) })
	require.Zero(t, failed)
	require.Equal(t, []string{fmt.Sprint(open)}, bansOfUser(client.moduleBotClient, target), "a group's own ban is left as it is")
	require.Equal(t, []int64{open}, took)
	require.Equal(t, []int64{open}, recordedChats(t, fed.FedID, target))

	unfban(t, bot, fed.FedID, target)
	require.Equal(t, []string{fmt.Sprint(open)}, unbannedChats(client.moduleBotClient, target))
	require.Empty(t, recordedChats(t, fed.FedID, target), "a confirmed unban drops the record")
}

func TestUnreadableMemberIsNotBannedByFanout(t *testing.T) {
	client := newModuleBotClient()
	client.errors["getChatMember"] = errors.New("Bad Request: chat not found")
	bot := newModuleTestBot(client)
	fed, target := fedForRecords(t, "Unreadable Fed")
	fedChatWithUsers(t, fed.FedID, target)
	fban(t, fed.FedID, target)

	failed, total := applyActiveFban(bot, fed.FedID, target, nil)
	require.Equal(t, []int{1, 1}, []int{failed, total})
	require.Empty(t, bansOfUser(client, target))
}

func TestFailedUnbanKeepsTheRecord(t *testing.T) {
	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	fed, target := fedForRecords(t, "Failed Unban Fed")
	chatID := fedChatWithUsers(t, fed.FedID, target)
	fban(t, fed.FedID, target)
	applyActiveFban(bot, fed.FedID, target, nil)
	client.errors["unbanChatMember"] = errors.New("Bad Request: not enough rights")

	unfban(t, bot, fed.FedID, target)
	require.Equal(t, []int64{chatID}, recordedChats(t, fed.FedID, target))

	require.NoError(t, federations.DeleteFederation(fed.FedID))
	require.Empty(t, recordedChats(t, fed.FedID, target), "/delfed removes the records")
}

func TestUntrackedBanKeepsTheOldUnfban(t *testing.T) {
	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	fed, target := fedForRecords(t, "Old Ban Fed")
	chatID := fedChatWithUsers(t, fed.FedID, target)
	fban(t, fed.FedID, target)
	// A ban stored before bans were recorded.
	require.NoError(t, db.DB.Model(&models.FederationBan{}).Where("fed_id = ? AND user_id = ?", fed.FedID, target).
		Update("tracked", false).Error)

	unfban(t, bot, fed.FedID, target)
	require.Equal(t, []string{fmt.Sprint(chatID)}, unbannedChats(client, target))
}

// A subscriber's passive ban is recorded under the federation that owns the ban, so its
// /unfban lifts it; while another federation of the chat's tree still bans, the record moves
// there instead.
func TestPassiveBanOfAParentFederationIsRecordedAndLifted(t *testing.T) {
	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	parent, target := fedForRecords(t, "Parent Fed")
	child, _ := fedForRecords(t, "Child Fed")
	require.NoError(t, federations.SubscribeFed(child.FedID, parent.FedID))
	chatID := fedChatWithUsers(t, child.FedID)
	group := gotgbot.Chat{Id: chatID, Type: "supergroup", Title: "fed chat"}
	fban(t, parent.FedID, target)

	_ = federationsModule.enforceFedBan(bot, newModuleMessageContext(bot, group, gotgbot.User{Id: target, FirstName: "T"}, "hi"))
	require.Equal(t, []int64{chatID}, recordedChats(t, parent.FedID, target))

	fban(t, child.FedID, target)
	unfban(t, bot, parent.FedID, target)
	require.Empty(t, unbannedChats(client, target), "the child federation still bans")
	require.Empty(t, recordedChats(t, parent.FedID, target))
	require.Equal(t, []int64{chatID}, recordedChats(t, child.FedID, target))

	unfban(t, bot, child.FedID, target)
	require.Equal(t, []string{fmt.Sprint(chatID)}, unbannedChats(client, target))
}

// An old ban has no records, so when another federation of the chat's tree still bans, that
// one takes the chat over and its /unfban lifts the ban. A recorded ban hands over only what
// it placed.
func TestUntrackedUnfbanHandsTheChatToTheRemainingBan(t *testing.T) {
	for name, tracked := range map[string]bool{"untracked": false, "tracked": true} {
		t.Run(name, func(t *testing.T) {
			client := newModuleBotClient()
			bot := newModuleTestBot(client)
			fed, target := fedForRecords(t, "Own Fed "+name)
			other, _ := fedForRecords(t, "Other Fed "+name)
			require.NoError(t, federations.SubscribeFed(fed.FedID, other.FedID))
			chatID := fedChatWithUsers(t, fed.FedID, target)
			fban(t, fed.FedID, target)
			fban(t, other.FedID, target)
			require.NoError(t, db.DB.Model(&models.FederationBan{}).Where("fed_id = ? AND user_id = ?", fed.FedID, target).
				Update("tracked", tracked).Error)

			unfban(t, bot, fed.FedID, target)
			require.Empty(t, unbannedChats(client, target), "the other federation still bans")

			var unbanned []string
			if !tracked {
				require.Equal(t, []int64{chatID}, recordedChats(t, other.FedID, target))
				unbanned = []string{fmt.Sprint(chatID)}
			} else {
				require.Empty(t, recordedChats(t, other.FedID, target))
			}
			unfban(t, bot, other.FedID, target)
			require.Equal(t, unbanned, unbannedChats(client, target))
		})
	}
}

func TestChatThatLeftTheFederationIsNotTouched(t *testing.T) {
	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	fed, target := fedForRecords(t, "Left Fed")
	chatID := fedChatWithUsers(t, fed.FedID, target)
	fban(t, fed.FedID, target)
	applyActiveFban(bot, fed.FedID, target, nil)
	require.NoError(t, federations.LeaveFed(chatID))

	unfban(t, bot, fed.FedID, target)
	require.Empty(t, unbannedChats(client, target))
	require.Empty(t, recordedChats(t, fed.FedID, target))
}

// A member the bot sees unbanned, by whoever, is no longer banned by the federation there, so
// a later ban of the group's own is never lifted by /unfban.
func TestSeenUnbanDropsTheRecord(t *testing.T) {
	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	fed, target := fedForRecords(t, "Seen Unban Fed")
	chatID := fedChatWithUsers(t, fed.FedID, target)
	fban(t, fed.FedID, target)
	applyActiveFban(bot, fed.FedID, target, nil)

	dispatcher := ext.NewDispatcher(nil)
	LoadFederations(dispatcher)
	user := gotgbot.User{Id: target, FirstName: "T"}
	require.NoError(t, dispatcher.ProcessUpdate(bot, &gotgbot.Update{UpdateId: 1, ChatMember: &gotgbot.ChatMemberUpdated{
		Chat:          gotgbot.Chat{Id: chatID, Type: "supergroup", Title: "fed chat"},
		From:          gotgbot.User{Id: 5, FirstName: "Admin"},
		OldChatMember: gotgbot.ChatMemberBanned{User: user},
		NewChatMember: gotgbot.ChatMemberLeft{User: user},
	}}, nil))
	require.Empty(t, recordedChats(t, fed.FedID, target))
}

// An old ban has no records of where it banned, so banning or importing it again must not
// make it tracked: /unfban would then lift nothing.
func TestBanningAnUntrackedBanAgainKeepsItUntracked(t *testing.T) {
	for name, again := range map[string]func(fedID string, userID int64) error{
		"fban": func(fedID string, userID int64) error {
			_, _, err := federations.Fban(fedID, userID, userID+1, "another reason")
			return err
		},
		"import": func(fedID string, userID int64) error {
			_, err := federations.ImportBans(fedID, []models.FederationBan{{UserID: userID, BannedBy: userID + 1}})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			client := newChatMemberClient()
			bot := client.bot()
			fed, target := fedForRecords(t, "Old Again Fed "+name)
			chatID := fedChatWithUsers(t, fed.FedID, target)
			fban(t, fed.FedID, target)
			require.NoError(t, db.DB.Model(&models.FederationBan{}).Where("fed_id = ? AND user_id = ?", fed.FedID, target).
				Update("tracked", false).Error)
			client.set(chatID, target, "kicked", "")

			require.NoError(t, again(fed.FedID, target))
			applyActiveFban(bot, fed.FedID, target, nil)
			unfban(t, bot, fed.FedID, target)
			require.Equal(t, []string{fmt.Sprint(chatID)}, unbannedChats(client.moduleBotClient, target))
		})
	}
}
