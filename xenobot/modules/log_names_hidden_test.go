//go:build testtools

package modules

import (
	"errors"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"
	logrustest "github.com/sirupsen/logrus/hooks/test"
	"gorm.io/gorm"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/reactions"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/media"
)

// TestLogsLeaveOutTitlesAndWords: the process log names a chat by its ID, never by its title, and a failed
// write or an empty attachment never by the word it is filed under.
func TestLogsLeaveOutTitlesAndWords(t *testing.T) {
	hook := logrustest.NewGlobal()
	t.Cleanup(func() { log.StandardLogger().ReplaceHooks(log.LevelHooks{}) })
	previous := log.GetLevel()
	log.SetLevel(log.DebugLevel)
	t.Cleanup(func() { log.SetLevel(previous) })

	const secret = "private-sentinel"
	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: secret}
	owner := gotgbot.User{Id: 777000, FirstName: "Telegram"}

	cmd, err := helpers.BuildCommandContext(bot, newModuleMessageContext(bot, chat, owner, "/clearadmincache"))
	if err != nil {
		t.Fatal(err)
	}
	_ = adminModule.clearAdminCache(cmd)

	name := "test:fail-reaction-writes"
	fail := func(tx *gorm.DB) { _ = tx.AddError(errors.New("write refused")) }
	if err := db.DB.Callback().Create().Before("gorm:create").Register(name, fail); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.DB.Callback().Create().Remove(name) })
	if err := db.DB.Callback().Delete().Before("gorm:delete").Register(name, fail); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.DB.Callback().Delete().Remove(name) })
	_ = reactions.AddReaction(chat.Id, secret, "👍")
	_ = reactions.RemoveReaction(chat.Id, secret)

	_, _ = media.Send(bot, media.Content{Name: secret, Text: "hi", MsgType: db.PHOTO}, media.Options{ChatID: chat.Id})

	entries := hook.AllEntries()
	if len(entries) < 4 {
		t.Fatalf("log lines = %d, want one for each step", len(entries))
	}
	for _, entry := range entries {
		line, _ := entry.String()
		if strings.Contains(line, secret) {
			t.Errorf("a log line carries the title or word: %s", line)
		}
	}
}
