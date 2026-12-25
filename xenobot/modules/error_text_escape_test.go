//go:build testtools

package modules

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"gorm.io/gorm"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/approvals"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// errTextMarkup is a database error whose text would break an HTML message.
const errTextMarkup = "bad <x> & y"

// failDeletesWith makes every delete statement fail with errTextMarkup until the test ends.
func failDeletesWith(t *testing.T) {
	t.Helper()
	name := "test:fail_delete_markup_" + t.Name()
	if err := db.DB.Callback().Delete().Before("gorm:delete").Register(name, func(tx *gorm.DB) {
		_ = tx.AddError(errors.New(errTextMarkup))
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}
	t.Cleanup(func() {
		if err := db.DB.Callback().Delete().Remove(name); err != nil {
			t.Errorf("remove callback: %v", err)
		}
	})
}

// wantNoErrorText checks that a failure report carries nothing of the error, raw or escaped.
func wantNoErrorText(t *testing.T, text string) {
	t.Helper()
	if text == "" || strings.Contains(text, "<x>") || strings.Contains(text, "&lt;x&gt;") {
		t.Fatalf("message %q carries the error text", text)
	}
}

// TestBackupResetFailureHidesError: a failed reset is reported in fixed words, so no error text reaches
// the HTML reply.
func TestBackupResetFailureHidesError(t *testing.T) {
	withRealLocales(t)
	tr := i18n.MustNewTranslator("en")
	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Reset Failure Group"}
	t.Cleanup(func() { dropPendingReset(chat.Id) })
	token, err := storePendingReset(chat.Id, []string{"notes"})
	if err != nil {
		t.Fatalf("storePendingReset() error = %v", err)
	}
	failDeletesWith(t)

	_ = backupModule.handleConfirmReset(bot, nil, tr, &chat, token)

	sends := client.callsFor("sendMessage")
	if len(sends) != 1 {
		t.Fatalf("sendMessage calls = %d, want the failure report", len(sends))
	}
	wantNoErrorText(t, fmt.Sprint(sends[0].Params["text"]))
}

// TestUnapproveAllFailureHidesError is the same for /unapproveall's edited message.
func TestUnapproveAllFailureHidesError(t *testing.T) {
	withRealLocales(t)
	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Approval Chat"}
	owner := gotgbot.User{Id: 777000, FirstName: "Telegram"}
	if err := approvals.AddApprovedUser(chat.Id, 42, owner.Id, "keep"); err != nil {
		t.Fatalf("AddApprovedUser setup error = %v", err)
	}
	t.Cleanup(func() { _ = approvals.RemoveAllApprovedUsers(chat.Id) })
	failDeletesWith(t)

	ctx := newModuleCallbackContext(bot, chat, owner, encodeCallbackData("rmAllApprovals", map[string]string{"a": "yes"}))
	_ = approvalsModule.unapproveAllCallback(bot, ctx)

	edits := client.callsFor("editMessageText")
	if len(edits) != 1 {
		t.Fatalf("editMessageText calls = %d, want the failure report", len(edits))
	}
	wantNoErrorText(t, fmt.Sprint(edits[0].Params["text"]))
}
