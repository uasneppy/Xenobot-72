//go:build testtools

package modules

import (
	"errors"
	"fmt"
	"testing"

	"gorm.io/gorm"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// failReads makes every query of table fail until the test ends.
func failReads(t *testing.T, table string) {
	t.Helper()
	name := fmt.Sprintf("log-test:fail:%s:%d", table, uniqueLinkOwnerID())
	err := db.DB.Callback().Query().Before("gorm:query").Register(name, func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == table {
			_ = tx.AddError(errors.New("read failed"))
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.DB.Callback().Query().Remove(name); err != nil {
			t.Error(err)
		}
	})
}

// A value that could not be read after the write is not posted as a change. Each row is stored
// first with a value other than the one a failed read would answer.
func TestCommandLogFailedRead(t *testing.T) {
	e := newCommandEnv(t)
	id := e.chat.Id
	chats := map[string]any{"chat_id": id}
	t.Cleanup(func() {
		for _, model := range []any{
			&models.RulesSettings{}, &models.CaptchaSettings{}, &models.NotesSettings{}, &models.PinSettings{},
			&models.ConnectionChatSettings{}, &models.DisableChatSettings{}, &models.FederationChat{},
		} {
			db.DB.Where(chats).Delete(model)
		}
	})
	for _, row := range []any{
		&models.RulesSettings{ChatId: id, Private: true, RulesBtn: "Read"},
		&models.CaptchaSettings{ChatID: id, MaxAttempts: 5, CaptchaMode: "math", Timeout: 2, FailureAction: "kick"},
		&models.NotesSettings{ChatId: id, Private: true},
		&models.PinSettings{ChatId: id, AntiChannelPin: true, CleanLinked: true},
		&models.ConnectionChatSettings{ChatId: id, AllowConnect: true},
		&models.DisableChatSettings{ChatId: id, DeleteCommands: true},
		&models.FederationChat{ChatID: id, FedID: "00000000-0000-0000-0000-000000000000", Quiet: true},
	} {
		if err := db.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	settingsListSeedBlacklist(t, id, "spam")
	for _, c := range []struct {
		name, table string
		read        func(logView) string
	}{
		{"private rules", "rules", privateRulesRead(id)},
		{"rules button", "rules", rulesButtonRead(id)},
		{"captcha attempts", "captcha_settings", captchaAttemptsRead(id)},
		{"private notes", (models.NotesSettings{}).TableName(), privateNotesRead(id)},
		{"anti channel pin", (models.PinSettings{}).TableName(), antiChannelPinRead(id)},
		{"clean linked", (models.PinSettings{}).TableName(), cleanLinkedRead(id)},
		{"allow connect", (models.ConnectionChatSettings{}).TableName(), allowConnectRead(id)},
		{"delete disabled", (models.DisableChatSettings{}).TableName(), disableDelRead(id)},
		{"federation quiet", (models.FederationChat{}).TableName(), fedQuietRead(id)},
		{"blacklist count", (models.BlacklistSettings{}).TableName(), commandCount(countBlacklist, id)},
	} {
		t.Run(c.name, func(t *testing.T) {
			e.t = t
			cache.ResetLocalForTest()
			e.redis.FlushAll()
			e.noPost(t, func() {
				done := commandSetting(e.bot, &e.chat, func() logActor { return logActorFrom(e.owner) }, "log_w_captcha_attempts", c.read)
				cache.ResetLocalForTest()
				e.redis.FlushAll()
				failReads(t, c.table)
				done()
			})
		})
	}
}
