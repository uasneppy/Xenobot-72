package modules

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/backup"
	"github.com/uasneppy/Xenobot-72/xenobot/db/federations"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/user"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// grantsBackup is a file that joins a federation, approves two users and lets anonymous
// admins act without the proof.
func grantsBackup(t *testing.T, chatID int64, fedID string) *backup.BackupFormat {
	t.Helper()
	modules := []string{backup.BackupModuleFederations, backup.BackupModuleApprovals, backup.BackupModuleAdmin}
	bkp := backup.NewBackupFormat(chatID, "g", 1, modules)
	bkp.Data[backup.BackupModuleFederations] = map[string]any{"membership": map[string]any{"fed_id": fedID}}
	bkp.Data[backup.BackupModuleApprovals] = map[string]any{"approved_users": []any{
		map[string]any{"user_id": 11}, map[string]any{"user_id": 12}, map[string]any{"user_id": 12},
	}}
	bkp.Data[backup.BackupModuleAdmin] = map[string]any{"admin_settings": map[string]any{"anon_admin": true}}
	return bkp
}

func TestImportGrantsText(t *testing.T) {
	withRealLocales(t)
	tr := i18n.MustNewTranslator("en")
	owner := uniquePositiveUserID()
	fed, err := federations.CreateFederation(owner, "Grant <Fed>")
	require.NoError(t, err)
	t.Cleanup(func() { _ = federations.DeleteFederation(fed.FedID) })
	t.Cleanup(func() { db.DB.Where("user_id = ?", owner).Delete(&models.User{}) })
	require.NoError(t, user.EnsureUserInDb(owner, "", "Own<er"))
	require.NoError(t, db.DB.Model(&models.User{}).Where("user_id = ?", owner).Update("name", "Own<er").Error)
	bkp := grantsBackup(t, -100, fed.FedID)

	text := backupImportGrantsText(tr, bkp, bkp.Modules)
	for _, part := range []string{"Grant &lt;Fed&gt;", fed.FedID, "2", "anonymous admins"} {
		require.Contains(t, text, part)
	}
	require.NotContains(t, text, "<Fed>")

	missing := uuid.NewString()
	unknown := backupImportGrantsText(tr, grantsBackup(t, -100, missing+"<x>"), []string{backup.BackupModuleFederations})
	require.Contains(t, unknown, "unknown")
	require.Contains(t, unknown, "&lt;x")
	require.NotContains(t, unknown, "anonymous", "a module not chosen grants nothing")

	require.Empty(t, backupImportGrantsText(tr, bkp, []string{backup.BackupModuleRules}))
}

func TestImportConfirmCardListsWhatItGrants(t *testing.T) {
	withRealLocales(t)
	chat := phase30NewEnglishChat(t, "Grant Group")
	// An owner of its own: the pause between two files of one person is per user.
	owner := gotgbot.User{Id: uniquePositiveUserID(), FirstName: "Owner"}
	client := phase30NewBackupClient(gotgbot.User{Id: 50302, FirstName: "Mod"})
	client.responses["getChatMember"] = []byte(fmt.Sprintf(
		`{"status":"creator","user":{"id":%d,"is_bot":false,"first_name":"Owner"}}`, owner.Id))
	bot := newModuleTestBot(client)
	data, err := grantsBackup(t, chat.Id, uuid.NewString()).ToJSON()
	require.NoError(t, err)

	oldBaseURL, oldClient := backupDownloadBaseURL, backupDownloadHTTPClient
	backupDownloadBaseURL = "https://example.invalid/file/bot"
	backupDownloadHTTPClient = &http.Client{Transport: backupRoundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(data)), Header: make(http.Header)}, nil
	})}
	t.Cleanup(func() { backupDownloadBaseURL, backupDownloadHTTPClient = oldBaseURL, oldClient })
	client.responses["getFile"] = []byte(`{"file_id":"f","file_path":"b.json"}`)

	ctx := newModuleMessageContext(bot, chat, owner, "/import")
	ctx.EffectiveMessage.ReplyToMessage = &gotgbot.Message{MessageId: 202, Date: 1, Chat: chat,
		Document: &gotgbot.Document{FileId: "f", FileName: "backup.json"}}
	_ = backupModule.importHandler(bot, ctx)

	msgs := client.callsFor("sendMessage")
	require.Len(t, msgs, 1)
	text := fmt.Sprint(msgs[0].Params["text"])
	require.Contains(t, text, "Confirm import")
	for _, part := range []string{"unknown", "2 users", "anonymous admins"} {
		require.Contains(t, text, part)
	}
}
