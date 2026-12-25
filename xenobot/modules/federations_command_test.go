package modules

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/stretchr/testify/require"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/federations"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/ratelimit"
)

func uniquePositiveUserID() int64 {
	return -uniqueModuleChatID()
}

func TestParseFedBanFileCSV(t *testing.T) {
	csv := "id,reason\n111,spam\n222,flood\n"
	bans, err := parseFedBanFile("bans.csv", []byte(csv))
	require.NoError(t, err)
	require.Len(t, bans, 2)
	require.Equal(t, int64(111), bans[0].UserID)
	require.Equal(t, "spam", bans[0].Reason)
	require.Equal(t, int64(222), bans[1].UserID)
}

func TestParseFedBanFileJSON(t *testing.T) {
	raw := `[{"id":333,"reason":"raid"},{"user_id":444,"reason":"scam"}]`
	bans, err := parseFedBanFile("bans.json", []byte(raw))
	require.NoError(t, err)
	require.Len(t, bans, 2)
	require.Equal(t, int64(333), bans[0].UserID)
	require.Equal(t, int64(444), bans[1].UserID)
}

func TestParseFedBanFileJSONL(t *testing.T) {
	raw := `{"id":555,"reason":"one"}` + "\n" + `{"id":666,"reason":"two"}` + "\n"
	bans, err := parseFedBanFile("bans.jsonl", []byte(raw))
	require.NoError(t, err)
	require.Len(t, bans, 2)
	require.Equal(t, int64(555), bans[0].UserID)
	require.Equal(t, int64(666), bans[1].UserID)
}

func TestParseFedBanFileRejectsEmpty(t *testing.T) {
	_, err := parseFedBanFile("bans.txt", []byte(""))
	require.Error(t, err)
}

func TestFormatFedBanJSONLRoundtrip(t *testing.T) {
	bans := []models.FederationBan{{UserID: 1, Reason: "a"}, {UserID: 2, Reason: "b"}}
	raw, err := formatFedBanJSONL(bans)
	require.NoError(t, err)
	parsed, err := parseFedBanFile("export.jsonl", raw)
	require.NoError(t, err)
	require.Len(t, parsed, 2)
}

func TestFormatFedBanCSVRoundtrip(t *testing.T) {
	bans := []models.FederationBan{{UserID: 9, Reason: "csv reason"}}
	raw, err := formatFedBanCSV(bans, true)
	require.NoError(t, err)
	require.True(t, strings.Contains(string(raw), "9"))
	parsed, err := parseFedBanFile("export.csv", raw)
	require.NoError(t, err)
	require.Equal(t, int64(9), parsed[0].UserID)
	require.Equal(t, "csv reason", parsed[0].Reason)
}

func TestNewFedCreatesFederation(t *testing.T) {
	bot := newModuleTestBot(newModuleBotClient())
	ownerID := uniquePositiveUserID()
	user := gotgbot.User{Id: ownerID, FirstName: "Owner"}
	chat := gotgbot.Chat{Id: ownerID, Type: "private", FirstName: "Owner"}
	ctx := newModuleMessageContext(bot, chat, user, "/newfed Rose Parity Fed")

	if err := federationsModule.newFed(bot, ctx); err != ext.EndGroups {
		t.Fatalf("newFed() error = %v, want EndGroups", err)
	}
	fed := federations.GetFedByOwner(ownerID)
	if fed == nil {
		t.Fatal("expected federation to be created")
	}
	t.Cleanup(func() { _ = federations.DeleteFederation(fed.FedID) })
	if fed.Name != "Rose Parity Fed" {
		t.Fatalf("name = %q", fed.Name)
	}
}

func TestJoinFedAndFban(t *testing.T) {
	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	owner := gotgbot.User{Id: 777000, FirstName: "Telegram"}
	fed, err := federations.CreateFederation(owner.Id, "Join Test Fed")
	require.NoError(t, err)
	t.Cleanup(func() { _ = federations.DeleteFederation(fed.FedID) })

	chatID := uniqueModuleChatID()
	group := gotgbot.Chat{Id: chatID, Type: "supergroup", Title: "Fed Chat"}
	joinCtx := newModuleMessageContext(bot, group, owner, "/joinfed "+fed.FedID)
	if err := federationsModule.joinFed(bot, joinCtx); err != ext.EndGroups {
		t.Fatalf("joinFed() error = %v, want EndGroups", err)
	}
	membership := federations.GetChatFed(chatID)
	if membership == nil || membership.FedID != fed.FedID {
		t.Fatalf("membership = %+v", membership)
	}

	fbanCtx := newModuleMessageContext(bot, group, owner, "/fban 12345 spam")
	if err := federationsModule.fban(bot, fbanCtx); err != ext.EndGroups {
		t.Fatalf("fban() error = %v, want EndGroups", err)
	}
	if federations.GetFedBan(fed.FedID, 12345) == nil {
		t.Fatal("expected fban to persist")
	}
}

func TestImportFBansNeedsFileAndSetFedLogInChannel(t *testing.T) {
	bot := newModuleTestBot(newModuleBotClient())
	ownerID := uniquePositiveUserID()
	owner := gotgbot.User{Id: ownerID, FirstName: "Owner"}
	fed, err := federations.CreateFederation(ownerID, "IO Fed")
	require.NoError(t, err)
	t.Cleanup(func() { _ = federations.DeleteFederation(fed.FedID) })
	pm := gotgbot.Chat{Id: ownerID, Type: "private", FirstName: "Owner"}

	if err := federationsModule.importFBans(bot, newModuleMessageContext(bot, pm, owner, "/importfbans")); err != ext.EndGroups {
		t.Fatalf("importFBans: %v", err)
	}
	if _, err := downloadTelegramFile(nil, ""); err == nil {
		t.Fatal("downloadTelegramFile should reject missing file")
	}

	channel := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "channel", Title: "Fed Log"}
	if err := federationsModule.setFedLog(bot, newModuleMessageContext(bot, channel, owner, "/setfedlog "+fed.FedID)); err != ext.EndGroups {
		t.Fatalf("setFedLog channel: %v", err)
	}
	// The channel post only records a marker: the federation owner's forward of it is what
	// sets the log (TestSetFedLogFlowThroughDispatcher).
	if got := federations.GetFed(fed.FedID).LogChatID; got != 0 {
		t.Fatalf("a channel post set the fed log to %d before the owner forwarded it", got)
	}

	if ownedFedOrReply(bot, newModuleMessageContext(bot, pm, owner, "/noop")) == nil {
		t.Fatal("ownedFedOrReply should find the fed")
	}
	stranger := gotgbot.User{Id: uniquePositiveUserID(), FirstName: "Other"}
	if ownedFedOrReply(bot, newModuleMessageContext(bot, pm, stranger, "/noop")) != nil {
		t.Fatal("ownedFedOrReply should be nil for a non-owner")
	}

	notifyFedAction(bot, federations.GetFed(fed.FedID), &stranger, "notify")
	applyActiveFban(bot, fed.FedID, 42, nil)
}

func TestJoinFedRejectsNonOwner(t *testing.T) {
	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	fed, err := federations.CreateFederation(uniquePositiveUserID(), "Owner Fed")
	require.NoError(t, err)
	t.Cleanup(func() { _ = federations.DeleteFederation(fed.FedID) })

	chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Fed Chat"}
	member := gotgbot.User{Id: 42, FirstName: "Member"}
	ctx := newModuleMessageContext(bot, chat, member, "/joinfed "+fed.FedID)
	if err := federationsModule.joinFed(bot, ctx); err != ext.EndGroups {
		t.Fatalf("joinFed() error = %v, want EndGroups", err)
	}
	if federations.GetChatFed(chat.Id) != nil {
		t.Fatal("non-owner must not join a federation")
	}
}

func TestParseToggleAndFedIDHelpers(t *testing.T) {
	on, ok := parseToggleArg("YES")
	if !ok || !on {
		t.Fatal("parseToggleArg yes")
	}
	off, ok := parseToggleArg("disable")
	if !ok || off {
		t.Fatal("parseToggleArg disable")
	}
	if _, ok := parseToggleArg("maybe"); ok {
		t.Fatal("parseToggleArg maybe")
	}
	if _, ok := parseFedID("not-a-uuid"); ok {
		t.Fatal("parseFedID should reject junk")
	}
	id, ok := parseFedID("550e8400-e29b-41d4-a716-446655440000")
	if !ok || id == "" {
		t.Fatal("parseFedID uuid")
	}
}

func TestFedLifecycleCommands(t *testing.T) {
	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	ownerID := uniquePositiveUserID()
	owner := gotgbot.User{Id: ownerID, FirstName: "Owner"}
	fed, err := federations.CreateFederation(ownerID, "Lifecycle Fed")
	require.NoError(t, err)
	t.Cleanup(func() { _ = federations.DeleteFederation(fed.FedID) })

	pm := gotgbot.Chat{Id: ownerID, Type: "private", FirstName: "Owner"}
	group := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Fed Group"}
	creator := gotgbot.User{Id: 777000, FirstName: "Telegram"}

	if err := federationsModule.newFed(bot, newModuleMessageContext(bot, group, owner, "/newfed x")); err != ext.EndGroups {
		t.Fatalf("newFed group-only: %v", err)
	}
	if err := federationsModule.renameFed(bot, newModuleMessageContext(bot, pm, owner, "/renamefed Renamed Fed")); err != ext.EndGroups {
		t.Fatalf("renameFed: %v", err)
	}
	if got := federations.GetFed(fed.FedID); got == nil || got.Name != "Renamed Fed" {
		t.Fatalf("rename did not persist: %+v", got)
	}

	if err := federationsModule.joinFed(bot, newModuleMessageContext(bot, pm, creator, "/joinfed "+fed.FedID)); err != ext.EndGroups {
		t.Fatalf("joinFed private: %v", err)
	}
	if err := federationsModule.joinFed(bot, newModuleMessageContext(bot, group, creator, "/joinfed not-an-id")); err != ext.EndGroups {
		t.Fatalf("joinFed invalid: %v", err)
	}
	joinCtx := newModuleMessageContext(bot, group, creator, "/joinfed "+fed.FedID)
	if err := federationsModule.joinFed(bot, joinCtx); err != ext.EndGroups {
		t.Fatalf("joinFed: %v", err)
	}
	if federations.GetChatFed(group.Id) == nil {
		t.Fatal("expected join")
	}

	if err := federationsModule.quietFed(bot, newModuleMessageContext(bot, group, creator, "/quietfed")); err != ext.EndGroups {
		t.Fatalf("quietFed missing: %v", err)
	}
	if err := federationsModule.quietFed(bot, newModuleMessageContext(bot, group, creator, "/quietfed on")); err != ext.EndGroups {
		t.Fatalf("quietFed on: %v", err)
	}
	if membership := federations.GetChatFed(group.Id); membership == nil || !membership.Quiet {
		t.Fatal("quietfed on did not persist")
	}

	if err := federationsModule.chatFed(bot, newModuleMessageContext(bot, group, creator, "/chatfed")); err != ext.EndGroups {
		t.Fatalf("chatFed: %v", err)
	}
	if err := federationsModule.fedInfo(bot, newModuleMessageContext(bot, group, creator, "/fedinfo")); err != ext.EndGroups {
		t.Fatalf("fedInfo: %v", err)
	}
	if err := federationsModule.fedAdmins(bot, newModuleMessageContext(bot, group, creator, "/fedadmins")); err != ext.EndGroups {
		t.Fatalf("fedAdmins: %v", err)
	}
	if err := federationsModule.myFeds(bot, newModuleMessageContext(bot, pm, owner, "/myfeds")); err != ext.EndGroups {
		t.Fatalf("myFeds: %v", err)
	}

	if err := federationsModule.leaveFed(bot, newModuleMessageContext(bot, group, creator, "/leavefed")); err != ext.EndGroups {
		t.Fatalf("leaveFed: %v", err)
	}
	if federations.GetChatFed(group.Id) != nil {
		t.Fatal("leavefed did not remove membership")
	}
}

func TestFedAdminPromoteDemoteAndToggles(t *testing.T) {
	bot := newModuleTestBot(newModuleBotClient())
	ownerID := uniquePositiveUserID()
	owner := gotgbot.User{Id: ownerID, FirstName: "Owner"}
	fed, err := federations.CreateFederation(ownerID, "Admin Fed")
	require.NoError(t, err)
	t.Cleanup(func() { _ = federations.DeleteFederation(fed.FedID) })
	pm := gotgbot.Chat{Id: ownerID, Type: "private", FirstName: "Owner"}

	if err := federationsModule.fedPromote(bot, newModuleMessageContext(bot, pm, owner, "/fedpromote 42")); err != ext.EndGroups {
		t.Fatalf("fedPromote: %v", err)
	}
	if !federations.IsFedAdmin(fed.FedID, 42) {
		t.Fatal("expected promoted admin")
	}
	if err := federationsModule.fedDemote(bot, newModuleMessageContext(bot, pm, owner, "/feddemote 42")); err != ext.EndGroups {
		t.Fatalf("fedDemote: %v", err)
	}
	if federations.IsFedAdmin(fed.FedID, 42) {
		t.Fatal("demote did not persist")
	}

	require.NoError(t, federations.PromoteFedAdmin(fed.FedID, 42))
	admin := gotgbot.User{Id: 42, FirstName: "Member"}
	if err := federationsModule.fedDemoteMe(bot, newModuleMessageContext(bot, pm, admin, "/feddemoteme "+fed.FedID)); err != ext.EndGroups {
		t.Fatalf("fedDemoteMe: %v", err)
	}
	if federations.IsFedAdmin(fed.FedID, 42) {
		t.Fatal("feddemoteme did not persist")
	}

	if err := federationsModule.fedReason(bot, newModuleMessageContext(bot, pm, owner, "/fedreason on")); err != ext.EndGroups {
		t.Fatalf("fedReason: %v", err)
	}
	if !federations.GetFed(fed.FedID).RequireReason {
		t.Fatal("fedreason on did not persist")
	}
	if err := federationsModule.fedNotif(bot, newModuleMessageContext(bot, pm, owner, "/fednotif off")); err != ext.EndGroups {
		t.Fatalf("fedNotif: %v", err)
	}
	if federations.GetFed(fed.FedID).NotifyOwner {
		t.Fatal("fednotif off did not persist")
	}
}

func TestUnfbanAndFedStat(t *testing.T) {
	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	owner := gotgbot.User{Id: uniquePositiveUserID(), FirstName: "Owner"}
	fed, err := federations.CreateFederation(owner.Id, "Ban Fed")
	require.NoError(t, err)
	t.Cleanup(func() { _ = federations.DeleteFederation(fed.FedID) })

	group := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Ban Chat"}
	creator := gotgbot.User{Id: 777000, FirstName: "Telegram"}
	require.NoError(t, federations.JoinFed(group.Id, group.Title, fed.FedID))
	require.NoError(t, federations.PromoteFedAdmin(fed.FedID, creator.Id))

	fbanCtx := newModuleMessageContext(bot, group, creator, "/fban 12345 spam")
	if err := federationsModule.fban(bot, fbanCtx); err != ext.EndGroups {
		t.Fatalf("fban: %v", err)
	}
	if federations.GetFedBan(fed.FedID, 12345) == nil {
		t.Fatal("expected fban")
	}
	if err := federationsModule.unfban(bot, newModuleMessageContext(bot, group, creator, "/unfban 12345")); err != ext.EndGroups {
		t.Fatalf("unfban: %v", err)
	}
	if federations.GetFedBan(fed.FedID, 12345) != nil {
		t.Fatal("unfban did not persist")
	}

	_, _, err = federations.Fban(fed.FedID, 12345, owner.Id, "again")
	require.NoError(t, err)
	if err := federationsModule.fedStat(bot, newModuleMessageContext(bot, group, creator, "/fedstat 12345")); err != ext.EndGroups {
		t.Fatalf("fedStat: %v", err)
	}
	if err := federationsModule.fedStat(bot, newModuleMessageContext(bot, group, creator, "/fedstat 12345 "+fed.FedID)); err != ext.EndGroups {
		t.Fatalf("fedStat reason: %v", err)
	}
}

func TestFedSubscribeLogExportAndDelete(t *testing.T) {
	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	ownerID := uniquePositiveUserID()
	// Typed /setfedlog in a group needs an administrator of that group.
	client.responses["getChatAdministrators"] = json.RawMessage(
		`[{"status":"administrator","user":{"id":999,"is_bot":true,"first_name":"Xenobot-72"}},` +
			`{"status":"administrator","user":{"id":` + strconv.FormatInt(ownerID, 10) + `,"is_bot":false,"first_name":"Owner"}}]`,
	)
	owner := gotgbot.User{Id: ownerID, FirstName: "Owner"}
	fed, err := federations.CreateFederation(ownerID, "Export Fed")
	require.NoError(t, err)
	t.Cleanup(func() { _ = federations.DeleteFederation(fed.FedID) })
	other, err := federations.CreateFederation(uniquePositiveUserID(), "Target Fed")
	require.NoError(t, err)
	t.Cleanup(func() { _ = federations.DeleteFederation(other.FedID) })
	pm := gotgbot.Chat{Id: ownerID, Type: "private", FirstName: "Owner"}

	if err := federationsModule.subFed(bot, newModuleMessageContext(bot, pm, owner, "/subfed "+other.FedID)); err != ext.EndGroups {
		t.Fatalf("subFed: %v", err)
	}
	if len(federations.ListSubscribedFedIDs(fed.FedID)) != 1 {
		t.Fatal("expected subscription")
	}
	if err := federationsModule.fedSubs(bot, newModuleMessageContext(bot, pm, owner, "/fedsubs")); err != ext.EndGroups {
		t.Fatalf("fedSubs: %v", err)
	}
	if err := federationsModule.unsubFed(bot, newModuleMessageContext(bot, pm, owner, "/unsubfed "+other.FedID)); err != ext.EndGroups {
		t.Fatalf("unsubFed: %v", err)
	}

	group := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Log Group"}
	if err := federationsModule.setFedLog(bot, newModuleMessageContext(bot, group, owner, "/setfedlog")); err != ext.EndGroups {
		t.Fatalf("setFedLog: %v", err)
	}
	if federations.GetFed(fed.FedID).LogChatID != group.Id {
		t.Fatal("setfedlog did not persist")
	}
	if err := federationsModule.unsetFedLog(bot, newModuleMessageContext(bot, pm, owner, "/unsetfedlog")); err != ext.EndGroups {
		t.Fatalf("unsetFedLog: %v", err)
	}
	if federations.GetFed(fed.FedID).LogChatID != 0 {
		t.Fatal("unsetfedlog did not clear")
	}

	_, _, err = federations.Fban(fed.FedID, 99, ownerID, "export")
	require.NoError(t, err)
	if err := federationsModule.fbanList(bot, newModuleMessageContext(bot, pm, owner, "/fbanlist json")); err != ext.EndGroups {
		t.Fatalf("fbanList: %v", err)
	}

	if err := federationsModule.delFed(bot, newModuleMessageContext(bot, pm, owner, "/delfed")); err != ext.EndGroups {
		t.Fatalf("delFed: %v", err)
	}
	data := fedDelfedButtonData(t, client)
	cb := newModuleCallbackContext(bot, pm, owner, data)
	if err := federationsModule.fedCallback(bot, cb); err != ext.EndGroups {
		t.Fatalf("fedCallback del: %v", err)
	}
	if federations.GetFed(fed.FedID) != nil {
		t.Fatal("expected federation to be deleted")
	}
}

// fedDelfedButtonData is the callback data of the Delete button on the last /delfed prompt the
// bot sent, so a test presses the button the bot drew.
func fedDelfedButtonData(t *testing.T, client *moduleBotClient) string {
	t.Helper()
	sends := client.callsFor("sendMessage")
	for i := len(sends) - 1; i >= 0; i-- {
		raw, err := json.Marshal(sends[i].Params["reply_markup"])
		if err != nil {
			continue
		}
		var markup gotgbot.InlineKeyboardMarkup
		if json.Unmarshal(raw, &markup) != nil {
			continue
		}
		for _, row := range markup.InlineKeyboard {
			for _, button := range row {
				if decoded, ok := decodeCallbackData(button.CallbackData, fedCallbackNamespace); ok && decoded.Fields["a"] == "del" {
					return button.CallbackData
				}
			}
		}
	}
	t.Fatal("no /delfed Delete button was sent")
	return ""
}

// TestDelfedStaleButtonDeletesNothing pins MAL-09: the Delete button names the federation it was
// drawn for, so a button left from a federation that is gone never deletes the owner's new one,
// and a button with no federation (an older build's) is stale too.
func TestDelfedStaleButtonDeletesNothing(t *testing.T) {
	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	ownerID := uniquePositiveUserID()
	owner := gotgbot.User{Id: ownerID, FirstName: "Owner"}
	pm := gotgbot.Chat{Id: ownerID, Type: "private"}

	old, err := federations.CreateFederation(ownerID, "Old Fed")
	require.NoError(t, err)
	if err := federationsModule.delFed(bot, newModuleMessageContext(bot, pm, owner, "/delfed")); err != ext.EndGroups {
		t.Fatalf("delFed: %v", err)
	}
	staleData := fedDelfedButtonData(t, client)
	require.NoError(t, federations.DeleteFederation(old.FedID))

	fresh, err := federations.CreateFederation(ownerID, "New Fed")
	require.NoError(t, err)
	t.Cleanup(func() { _ = federations.DeleteFederation(fresh.FedID) })

	for _, data := range []string{staleData, encodeCallbackData(fedCallbackNamespace, map[string]string{"a": "del"})} {
		if err := federationsModule.fedCallback(bot, newModuleCallbackContext(bot, pm, owner, data)); err != ext.EndGroups {
			t.Fatalf("fedCallback: %v", err)
		}
		if federations.GetFed(fresh.FedID) == nil {
			t.Fatalf("a stale Delete button %q deleted the owner's new federation", data)
		}
	}
}

func TestEnforceFedBanOnJoinAndMessage(t *testing.T) {
	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	ownerID := uniquePositiveUserID()
	fed, err := federations.CreateFederation(ownerID, "Enforce Fed")
	require.NoError(t, err)
	t.Cleanup(func() { _ = federations.DeleteFederation(fed.FedID) })

	group := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Enforce Chat"}
	require.NoError(t, federations.JoinFed(group.Id, group.Title, fed.FedID))
	_, _, err = federations.Fban(fed.FedID, 42, ownerID, "raid")
	require.NoError(t, err)

	member := gotgbot.User{Id: 42, FirstName: "Member"}
	joinCtx := newModuleMessageContext(bot, group, member, "hello")
	joinCtx.EffectiveMessage.NewChatMembers = []gotgbot.User{member}
	if err := federationsModule.enforceFedBan(bot, joinCtx); err != ext.ContinueGroups {
		t.Fatalf("enforceFedBan join: %v", err)
	}
	if calls := client.callsFor("banChatMember"); len(calls) == 0 {
		t.Fatal("expected ban on fban join")
	}

	msgCtx := newModuleMessageContext(bot, group, member, "still here")
	if err := federationsModule.enforceFedBan(bot, msgCtx); err != ext.ContinueGroups {
		t.Fatalf("enforceFedBan message: %v", err)
	}
}

func TestParseFedBanCSVWithoutHeader(t *testing.T) {
	bans, err := parseFedBanFile("bans.csv", []byte("888,no header\n"))
	require.NoError(t, err)
	require.Equal(t, int64(888), bans[0].UserID)
}

func TestAnyToInt64ViaJSON(t *testing.T) {
	raw := `{"id":"777","reason":"str"}` + "\n" + `{"user_id":12,"reason":"n"}` + "\n"
	bans, err := parseFedBanFile("bans.jsonl", []byte(raw))
	require.NoError(t, err)
	require.Equal(t, int64(777), bans[0].UserID)
	require.Equal(t, int64(12), bans[1].UserID)
}

func TestImportFBansFromCSVDocument(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("id,reason\n4242,imported\n"))
	}))
	t.Cleanup(server.Close)
	oldBaseURL := backupDownloadBaseURL
	oldHTTPClient := backupDownloadHTTPClient
	backupDownloadBaseURL = server.URL + "/file/bot"
	backupDownloadHTTPClient = server.Client()
	t.Cleanup(func() {
		backupDownloadBaseURL = oldBaseURL
		backupDownloadHTTPClient = oldHTTPClient
	})

	client := newModuleBotClient()
	client.responses["getFile"] = json.RawMessage(
		`{"file_id":"fed-bans","file_path":"fbans/bans.csv"}`,
	)
	bot := newModuleTestBot(client)
	ownerID := uniquePositiveUserID()
	owner := gotgbot.User{Id: ownerID, FirstName: "Owner"}
	fed, err := federations.CreateFederation(ownerID, "Import CSV Fed")
	require.NoError(t, err)
	t.Cleanup(func() { _ = federations.DeleteFederation(fed.FedID) })
	pm := gotgbot.Chat{Id: ownerID, Type: "private", FirstName: "Owner"}

	ctx := newModuleMessageContext(bot, pm, owner, "/importfbans")
	ctx.EffectiveMessage.ReplyToMessage = &gotgbot.Message{
		MessageId: 77,
		Date:      1,
		Chat:      pm,
		Document:  &gotgbot.Document{FileId: "fed-bans", FileName: "bans.csv", FileSize: 24},
	}
	if err := federationsModule.importFBans(bot, ctx); err != ext.EndGroups {
		t.Fatalf("importFBans: %v", err)
	}
	if federations.GetFedBan(fed.FedID, 4242) == nil {
		t.Fatal("imported ban missing")
	}

	tr := i18n.MustNewTranslator("en")
	tooBig, _ := downloadFedBanDocument(bot, &gotgbot.Document{
		FileId: "x", FileName: "bans.csv", FileSize: maxBackupFileSize + 1,
	}, tr)
	if tooBig != nil {
		t.Fatal("oversized import should be rejected")
	}
}

// TestParseFedBanFileStopsAtTheRowCap holds the row cap of the ban list parsers (review B11):
// federations.MaxImportBans usable rows parse, one more returns errFedBanFileTooLong in every
// format, rows without a usable ID do not count, and a JSON array that is cut off or followed
// by other text is still a bad file.
func TestParseFedBanFileStopsAtTheRowCap(t *testing.T) {
	build := func(rows int, open, row, sep, end string) []byte {
		var b strings.Builder
		b.WriteString(open)
		for i := 0; i < rows; i++ {
			if i > 0 {
				b.WriteString(sep)
			}
			b.WriteString(strings.ReplaceAll(row, "ID", strconv.Itoa(8_000_000+i)))
		}
		b.WriteString(end)
		return []byte(b.String())
	}
	for _, format := range []struct{ name, file, open, row, sep, end string }{
		{"csv with a header", "bans.csv", "id,reason\n0,no id\n", "ID,raid", "\n", "\n"},
		{"csv without a header", "bans.csv", "", "ID", "\n", "\n"},
		{"json array", "bans.json", `[{"id":0},`, `{"id":ID,"reason":"raid"}`, ",", "]"},
		{"json lines", "bans.jsonl", `{"id":-1}` + "\n", `{"user_id":ID}`, "\n", "\n"},
	} {
		t.Run(format.name, func(t *testing.T) {
			atCap, err := parseFedBanFile(format.file,
				build(federations.MaxImportBans, format.open, format.row, format.sep, format.end))
			require.NoError(t, err)
			require.Len(t, atCap, federations.MaxImportBans)
			require.Equal(t, int64(8_000_000), atCap[0].UserID)

			over, err := parseFedBanFile(format.file,
				build(federations.MaxImportBans+1, format.open, format.row, format.sep, format.end))
			require.ErrorIs(t, err, errFedBanFileTooLong)
			require.Nil(t, over)
		})
	}

	for name, raw := range map[string]string{
		"cut off":       `[{"id":333,"reason":"raid"}`,
		"text after it": `[{"id":333,"reason":"raid"}] {"id":444}`,
	} {
		if bans, err := parseFedBanFile("bans.json", []byte(raw)); err == nil {
			t.Errorf("a JSON list that is %s parsed into %d bans, want an error", name, len(bans))
		}
	}
}

// TestImportFBansCapAndCooldown holds the limits of /importfbans (review B11): a list of more
// than federations.MaxImportBans bans answers feds_import_too_many, writes nothing and gives
// the federation's cooldown back; an import that wrote its bans keeps the cooldown for
// ratelimit.DefaultImportCooldown under xenobot:fed:import:<fed>, and until it ends the next
// import answers feds_import_wait and writes nothing.
func TestImportFBansCapAndCooldown(t *testing.T) {
	redisServer := withMiniredisServer(t)
	withRealLocales(t)

	const over = federations.MaxImportBans + 1
	var big strings.Builder
	big.WriteString("id,reason\n")
	for i := 0; i < over; i++ {
		big.WriteString(strconv.Itoa(7_000_000+i) + ",raid\n")
	}
	bigCSV := big.String()
	first := uniquePositiveUserID()
	second := uniquePositiveUserID()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "big.csv"):
			_, _ = w.Write([]byte(bigCSV))
		case strings.HasSuffix(r.URL.Path, "second.csv"):
			_, _ = w.Write([]byte("id,reason\n" + strconv.FormatInt(second, 10) + ",later\n"))
		default:
			_, _ = w.Write([]byte("id,reason\n" + strconv.FormatInt(first, 10) + ",imported\n"))
		}
	}))
	t.Cleanup(server.Close)
	oldBaseURL := backupDownloadBaseURL
	oldHTTPClient := backupDownloadHTTPClient
	backupDownloadBaseURL = server.URL + "/file/bot"
	backupDownloadHTTPClient = server.Client()
	t.Cleanup(func() {
		backupDownloadBaseURL = oldBaseURL
		backupDownloadHTTPClient = oldHTTPClient
	})

	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	ownerID := uniquePositiveUserID()
	owner := gotgbot.User{Id: ownerID, FirstName: "Owner"}
	fed, err := federations.CreateFederation(ownerID, "Import Limits Fed")
	require.NoError(t, err)
	t.Cleanup(func() {
		ratelimit.GetBackupRateLimiter().ReleaseFedImport(fed.FedID)
		_ = federations.DeleteFederation(fed.FedID)
		db.DB.Where("user_id IN ?", []int64{ownerID, first, second}).Delete(&models.User{})
	})
	pm := gotgbot.Chat{Id: ownerID, Type: "private", FirstName: "Owner"}
	cooldownKey := "xenobot:fed:import:" + fed.FedID

	// run sends /importfbans as a reply to the named file and returns the one reply it got.
	run := func(path string) string {
		t.Helper()
		client.mu.Lock()
		client.responses["getFile"] = json.RawMessage(`{"file_id":"fed-bans","file_path":"fbans/` + path + `"}`)
		client.mu.Unlock()
		before := len(client.callsFor("sendMessage"))
		ctx := newModuleMessageContext(bot, pm, owner, "/importfbans")
		ctx.EffectiveMessage.ReplyToMessage = &gotgbot.Message{
			MessageId: 77,
			Date:      1,
			Chat:      pm,
			Document:  &gotgbot.Document{FileId: "fed-bans", FileName: "bans.csv", FileSize: 24},
		}
		if err := federationsModule.importFBans(bot, ctx); err != ext.EndGroups {
			t.Fatalf("importFBans of %s: %v", path, err)
		}
		redisServer.Del(importAttemptKeyOf(owner.Id))
		sent := client.callsFor("sendMessage")
		if len(sent) != before+1 {
			t.Fatalf("importFBans of %s sent %d replies, want 1", path, len(sent)-before)
		}
		return fmt.Sprint(sent[len(sent)-1].Params["text"])
	}
	tr := ctxTr(newModuleMessageContext(bot, pm, owner, "/importfbans"))
	text := func(key string, params i18n.TranslationParams) string {
		t.Helper()
		out, err := tr.GetString(key, params)
		if err != nil || out == "" {
			t.Fatalf("text %s: %q, %v", key, out, err)
		}
		return out
	}

	want := text("feds_import_too_many", i18n.TranslationParams{"limit": federations.MaxImportBans})
	if !strings.Contains(want, strconv.Itoa(federations.MaxImportBans)) {
		t.Fatalf("feds_import_too_many does not name the limit: %q", want)
	}
	if got := run("big.csv"); got != want {
		t.Fatalf("a list over the cap answered %q, want %q", got, want)
	}
	if n := federations.CountFedBans(fed.FedID); n != 0 {
		t.Fatalf("a list over the cap left %d bans", n)
	}
	if redisServer.Exists(cooldownKey) {
		t.Fatal("a refused list kept the federation's import cooldown")
	}

	want = text("feds_import_ok", i18n.TranslationParams{"count": 1})
	if got := run("first.csv"); got != want {
		t.Fatalf("the first import answered %q, want %q", got, want)
	}
	if federations.GetFedBan(fed.FedID, first) == nil {
		t.Fatal("the first import did not write its ban")
	}
	if !redisServer.Exists(cooldownKey) || redisServer.TTL(cooldownKey) != ratelimit.DefaultImportCooldown {
		t.Fatalf("after an import the cooldown key %s has TTL %v, want %v",
			cooldownKey, redisServer.TTL(cooldownKey), ratelimit.DefaultImportCooldown)
	}

	want = text("feds_import_wait", i18n.TranslationParams{"minutes": 10})
	if got := run("second.csv"); got != want {
		t.Fatalf("an import inside the cooldown answered %q, want %q", got, want)
	}
	if federations.GetFedBan(fed.FedID, second) != nil {
		t.Fatal("an import inside the cooldown wrote its ban")
	}

	redisServer.FastForward(ratelimit.DefaultImportCooldown)
	want = text("feds_import_ok", i18n.TranslationParams{"count": 1})
	if got := run("second.csv"); got != want {
		t.Fatalf("the import after the cooldown answered %q, want %q", got, want)
	}
	if federations.GetFedBan(fed.FedID, second) == nil {
		t.Fatal("the import after the cooldown did not write its ban")
	}
}

func TestFbanInPrivateAndEmptyExport(t *testing.T) {
	bot := newModuleTestBot(newModuleBotClient())
	ownerID := uniquePositiveUserID()
	owner := gotgbot.User{Id: ownerID, FirstName: "Owner"}
	fed, err := federations.CreateFederation(ownerID, "Private Fban Fed")
	require.NoError(t, err)
	t.Cleanup(func() { _ = federations.DeleteFederation(fed.FedID) })
	pm := gotgbot.Chat{Id: ownerID, Type: "private", FirstName: "Owner"}

	if err := federationsModule.fbanList(bot, newModuleMessageContext(bot, pm, owner, "/fbanlist")); err != ext.EndGroups {
		t.Fatalf("empty fbanList: %v", err)
	}
	if err := federationsModule.fban(bot, newModuleMessageContext(bot, pm, owner, "/fban 888 spam")); err != ext.EndGroups {
		t.Fatalf("private fban: %v", err)
	}
	if federations.GetFedBan(fed.FedID, 888) == nil {
		t.Fatal("private fban did not persist")
	}
	if err := federationsModule.fbanList(bot, newModuleMessageContext(bot, pm, owner, "/fbanlist csv")); err != ext.EndGroups {
		t.Fatalf("csv fbanList: %v", err)
	}
	if err := federationsModule.fbanList(bot, newModuleMessageContext(bot, pm, owner, "/fbanlist minicsv")); err != ext.EndGroups {
		t.Fatalf("minicsv fbanList: %v", err)
	}

	require.NoError(t, federations.SetRequireReason(fed.FedID, true))
	if err := federationsModule.fban(bot, newModuleMessageContext(bot, pm, owner, "/fban 889")); err != ext.EndGroups {
		t.Fatalf("fban missing reason: %v", err)
	}
	if federations.GetFedBan(fed.FedID, 889) != nil {
		t.Fatal("reason-required fban should not persist")
	}
}

func TestJoinFedAlreadyJoinedOtherFederation(t *testing.T) {
	bot := newModuleTestBot(newModuleBotClient())
	first, err := federations.CreateFederation(uniquePositiveUserID(), "First")
	require.NoError(t, err)
	t.Cleanup(func() { _ = federations.DeleteFederation(first.FedID) })
	second, err := federations.CreateFederation(uniquePositiveUserID(), "Second")
	require.NoError(t, err)
	t.Cleanup(func() { _ = federations.DeleteFederation(second.FedID) })

	group := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Two Feds"}
	creator := gotgbot.User{Id: 777000, FirstName: "Telegram"}
	require.NoError(t, federations.JoinFed(group.Id, group.Title, first.FedID))
	if err := federationsModule.joinFed(bot, newModuleMessageContext(bot, group, creator, "/joinfed "+second.FedID)); err != ext.EndGroups {
		t.Fatalf("joinFed other: %v", err)
	}
	if got := federations.GetChatFed(group.Id); got == nil || got.FedID != first.FedID {
		t.Fatalf("should stay in first fed, got %+v", got)
	}
}

func TestFedCommandErrorPaths(t *testing.T) {
	bot := newModuleTestBot(newModuleBotClient())
	ownerID := uniquePositiveUserID()
	owner := gotgbot.User{Id: ownerID, FirstName: "Owner"}
	fed, err := federations.CreateFederation(ownerID, "Errors Fed")
	require.NoError(t, err)
	t.Cleanup(func() { _ = federations.DeleteFederation(fed.FedID) })
	pm := gotgbot.Chat{Id: ownerID, Type: "private", FirstName: "Owner"}
	group := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Err Group"}
	quietGroup := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Quiet Group"}
	require.NoError(t, federations.JoinFed(quietGroup.Id, quietGroup.Title, fed.FedID))
	member := gotgbot.User{Id: 42, FirstName: "Member"}
	creator := gotgbot.User{Id: 777000, FirstName: "Telegram"}

	cases := []struct {
		name string
		chat gotgbot.Chat
		from gotgbot.User
		text string
		run  func(*gotgbot.Bot, *ext.Context) error
	}{
		{"newfed empty", pm, owner, "/newfed", federationsModule.newFed},
		{"newfed already owns", pm, owner, "/newfed Another", federationsModule.newFed},
		{"rename empty", pm, owner, "/renamefed", federationsModule.renameFed},
		{"rename missing", pm, member, "/renamefed X", federationsModule.renameFed},
		{"delfed group", group, owner, "/delfed", federationsModule.delFed},
		{"delfed none", pm, member, "/delfed", federationsModule.delFed},
		{"join missing fed", group, creator, "/joinfed 550e8400-e29b-41d4-a716-446655440000", federationsModule.joinFed},
		{"leave private", pm, creator, "/leavefed", federationsModule.leaveFed},
		{"leave member", group, member, "/leavefed", federationsModule.leaveFed},
		{"leave none", group, creator, "/leavefed", federationsModule.leaveFed},
		{"quiet private", pm, creator, "/quietfed on", federationsModule.quietFed},
		{"quiet member", group, member, "/quietfed on", federationsModule.quietFed},
		{"quiet none", group, creator, "/quietfed on", federationsModule.quietFed},
		{"quiet junk", quietGroup, creator, "/quietfed maybe", federationsModule.quietFed},
		{"info invalid", pm, owner, "/fedinfo nope", federationsModule.fedInfo},
		{"info missing", pm, member, "/fedinfo", federationsModule.fedInfo},
		{"admins invalid", pm, owner, "/fedadmins nope", federationsModule.fedAdmins},
		{"admins none", pm, member, "/fedadmins", federationsModule.fedAdmins},
		{"chatfed private", pm, owner, "/chatfed", federationsModule.chatFed},
		{"chatfed none", group, creator, "/chatfed", federationsModule.chatFed},
		{"myfeds none", pm, member, "/myfeds", federationsModule.myFeds},
		{"promote none", pm, owner, "/fedpromote", federationsModule.fedPromote},
		{"promote self", pm, owner, "/fedpromote " + strconv.FormatInt(ownerID, 10), federationsModule.fedPromote},
		{"demoteme invalid", pm, member, "/feddemoteme nope", federationsModule.fedDemoteMe},
		{"reason missing", pm, owner, "/fedreason", federationsModule.fedReason},
		{"reason junk", pm, owner, "/fedreason maybe", federationsModule.fedReason},
		{"fban missing user", pm, owner, "/fban", federationsModule.fban},
		{"fban self", pm, owner, "/fban " + strconv.FormatInt(ownerID, 10), federationsModule.fban},
		{"unfban missing", pm, owner, "/unfban 1", federationsModule.unfban},
		{"sub self", pm, owner, "/subfed " + fed.FedID, federationsModule.subFed},
		{"sub invalid", pm, owner, "/subfed nope", federationsModule.subFed},
		{"unsub missing", pm, owner, "/unsubfed 550e8400-e29b-41d4-a716-446655440000", federationsModule.unsubFed},
		{"setfedlog private", pm, owner, "/setfedlog", federationsModule.setFedLog},
		{"setfedlog channel no id", gotgbot.Chat{Id: uniqueModuleChatID(), Type: "channel", Title: "C"}, owner, "/setfedlog", federationsModule.setFedLog},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := newModuleMessageContext(bot, tc.chat, tc.from, tc.text)
			if err := tc.run(bot, ctx); err != ext.EndGroups {
				t.Fatalf("%s: %v", tc.name, err)
			}
		})
	}

	noop := encodeCallbackData(fedCallbackNamespace, map[string]string{"a": "noop"})
	if err := federationsModule.fedCallback(bot, newModuleCallbackContext(bot, pm, owner, noop)); err != ext.EndGroups {
		t.Fatalf("callback noop: %v", err)
	}
	stale := encodeCallbackData(fedCallbackNamespace, map[string]string{"a": "nope"})
	if err := federationsModule.fedCallback(bot, newModuleCallbackContext(bot, pm, owner, stale)); err != ext.EndGroups {
		t.Fatalf("callback stale: %v", err)
	}
}
