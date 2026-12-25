//go:build testtools

package modules

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/uasneppy/Xenobot-72/xenobot/db/backup"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// TestFailureRepliesKeepTheDetailToTheLog: a failure shown to people is a fixed text, never the error's.
func TestFailureRepliesKeepTheDetailToTheLog(t *testing.T) {
	withRealLocales(t)
	const detail = "internal-detail-sentinel"
	owner := gotgbot.User{Id: 777000, FirstName: "Telegram"}
	newChat := func() (*moduleBotClient, *gotgbot.Bot, gotgbot.Chat) {
		client := newModuleBotClient()
		return client, newModuleTestBot(client), gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Errors"}
	}
	wantReply := func(t *testing.T, client *moduleBotClient) string {
		t.Helper()
		calls := client.callsFor("sendMessage")
		if len(calls) == 0 {
			calls = client.callsFor("editMessageText")
		}
		if len(calls) == 0 {
			t.Fatal("no reply")
		}
		text, _ := calls[len(calls)-1].Params["text"].(string)
		if text == "" || strings.Contains(text, detail) || strings.Contains(text, "%s") || strings.Contains(text, "{error}") {
			t.Fatalf("reply = %q, want a fixed text", text)
		}
		return text
	}

	t.Run("invite link", func(t *testing.T) {
		client, bot, chat := newChat()
		client.errors["getChat"] = errors.New(detail)
		cmd, err := helpers.BuildCommandContext(bot, newModuleMessageContext(bot, chat, owner, "/invitelink"))
		if err != nil {
			t.Fatal(err)
		}
		_ = adminModule.getinvitelink(cmd)
		wantReply(t, client)
	})

	t.Run("purgefrom mark", func(t *testing.T) {
		client, bot, chat := newChat()
		client.errors["deleteMessage"] = errors.New(detail)
		delMsgs.Delete(purgeMark(chat.Id, owner.Id))
		_ = purgesModule.purgeFrom(bot, newPurgeReplyContext(bot, chat, owner, "/purgefrom", 320, 319))
		wantReply(t, client)
	})

	press := func(bot *gotgbot.Bot, chat gotgbot.Chat, action, token string) {
		data := encodeCallbackData("backup", map[string]string{"a": action, "c": strconv.FormatInt(chat.Id, 10), "t": token})
		_ = backupModule.backupCallbackHandler(bot, newModuleCallbackContext(bot, chat, owner, data))
	}
	wantText := func(t *testing.T, client *moduleBotClient, chat gotgbot.Chat, key string) {
		t.Helper()
		want, _ := i18n.MustNewTranslator(lang.GetGroupLanguage(context.Background(), chat.Id)).GetString(key)
		if got := wantReply(t, client); got != want {
			t.Fatalf("reply = %q, want %q", got, want)
		}
	}

	t.Run("backup import", func(t *testing.T) {
		client, bot, chat := newChat()
		bkp := backup.NewBackupFormat(chat.Id, chat.Title, owner.Id, []string{"rules"})
		bkp.Data["rules"] = detail
		token, err := storePendingImport(chat.Id, bkp, []string{"rules"})
		if err != nil {
			t.Fatal(err)
		}
		press(bot, chat, backupActionConfirmImport, token)
		wantText(t, client, chat, "backup_import_failed")
	})
}
