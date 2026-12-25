package modules

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"
	logrustest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/federations"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// failTableReads makes every query of the table fail until the test ends.
func failTableReads(t *testing.T, table string) {
	t.Helper()
	name := fmt.Sprintf("fed-test:fail-read:%s:%d", table, uniqueModuleChatID())
	require.NoError(t, db.DB.Callback().Query().Before("gorm:query").Register(name, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == table {
			_ = tx.AddError(errors.New("read failed"))
		}
	}))
	t.Cleanup(func() { _ = db.DB.Callback().Query().Remove(name) })
}

func TestUnreadableFedSubscriptionsKeepTheBan(t *testing.T) {
	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	fed, err := federations.CreateFederation(uniquePositiveUserID(), "Read Fault Fed")
	require.NoError(t, err)
	t.Cleanup(func() { _ = federations.DeleteFederation(fed.FedID) })
	target := uniquePositiveUserID()
	t.Cleanup(func() { db.DB.Where("user_id IN ?", []int64{fed.OwnerID, target}).Delete(&models.User{}) })
	fedChatWithUsers(t, fed.FedID, target)

	failTableReads(t, models.FederationSub{}.TableName())
	applyActiveUnfban(bot, fed.FedID, target, false, nil)
	require.Empty(t, unbansOf(client, target), "the subscriptions could not be read, so nothing is unbanned")
}

func TestPassiveFedBanReadErrorBansNobodyAndWarnsOnce(t *testing.T) {
	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	fed, err := federations.CreateFederation(uniquePositiveUserID(), "Passive Fault Fed")
	require.NoError(t, err)
	t.Cleanup(func() { _ = federations.DeleteFederation(fed.FedID) })
	target := uniquePositiveUserID()
	t.Cleanup(func() { db.DB.Where("user_id IN ?", []int64{fed.OwnerID, target}).Delete(&models.User{}) })
	group := gotgbot.Chat{Id: fedChatWithUsers(t, fed.FedID), Type: "supergroup", Title: "fed chat"}
	user := gotgbot.User{Id: target, FirstName: "Secretname"}

	hook := logrustest.NewGlobal()
	t.Cleanup(hook.Reset)
	failTableReads(t, models.FederationBan{}.TableName())

	for range 2 {
		_ = federationsModule.enforceFedBan(bot, newModuleMessageContext(bot, group, user, "hello"))
	}
	require.Empty(t, client.callsFor("banChatMember"), "no ban on a guess")
	var warns []string
	for _, e := range hook.AllEntries() {
		if e.Level == log.WarnLevel && strings.Contains(e.Message, "[Federations]") {
			warns = append(warns, e.Message)
		}
	}
	require.Len(t, warns, 1, "one warning per chat per hour")
	require.Contains(t, warns[0], fmt.Sprint(group.Id))
	require.Contains(t, warns[0], fmt.Sprint(target))
	require.NotContains(t, warns[0], "Secretname")
}
