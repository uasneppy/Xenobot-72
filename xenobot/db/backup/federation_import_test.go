package backup

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

func TestImportDoesNotJoinAFederationThatDoesNotExist(t *testing.T) {
	const chatID = int64(-1009977001122)
	current := models.FederationChat{FedID: uuid.NewString(), ChatID: chatID}
	require.NoError(t, db.DB.Create(&current).Error)
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.FederationChat{})
		db.DB.Where("chat_id = ?", chatID).Delete(&models.Chat{})
	})

	bkp := NewBackupFormat(chatID, "g", 1, []string{BackupModuleFederations})
	bkp.Data[BackupModuleFederations] = map[string]any{"membership": map[string]any{"fed_id": uuid.NewString()}}
	_, err := ImportChatDataReport(chatID, bkp, nil)
	require.NoError(t, err)

	var rows []models.FederationChat
	require.NoError(t, db.DB.Where("chat_id = ?", chatID).Find(&rows).Error)
	require.Len(t, rows, 1)
	require.Equal(t, current.FedID, rows[0].FedID, "the group stays where it was")
}
