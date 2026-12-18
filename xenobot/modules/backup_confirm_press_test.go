package modules

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/rules"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/ratelimit"
)

// backupConfirmCardID is the message ID of the confirm card the test presses come from.
const backupConfirmCardID = 102

// setBackupStartedAt makes the bot look started at the given time for one test.
func setBackupStartedAt(t *testing.T, started time.Time) {
	t.Helper()
	previous := backupStartedAt
	backupStartedAt = started
	t.Cleanup(func() { backupStartedAt = previous })
}

// pressBackupConfirmCard presses the Confirm button of a /import or /reset card that was posted
// at the given time, as the group's owner.
func pressBackupConfirmCard(t *testing.T, bot *gotgbot.Bot, chat gotgbot.Chat, action, token string, posted time.Time) {
	t.Helper()
	owner := gotgbot.User{Id: 777000, FirstName: "Telegram"}
	card := gotgbot.Message{
		MessageId: backupConfirmCardID,
		Date:      posted.Unix(),
		Chat:      chat,
		From:      &owner,
		Text:      "confirm card",
	}
	query := &gotgbot.CallbackQuery{
		Id:           "backup-confirm-press",
		From:         owner,
		Message:      card,
		ChatInstance: "test-chat-instance",
		Data: encodeCallbackData("backup", map[string]string{
			"a": action,
			"c": strconv.FormatInt(chat.Id, 10),
			"t": token,
		}),
	}
	ctx := ext.NewContext(bot, &gotgbot.Update{UpdateId: 2, CallbackQuery: query}, nil)
	if err := backupModule.backupCallbackHandler(bot, ctx); err != ext.EndGroups {
		t.Fatalf("backupCallbackHandler() = %v, want ext.EndGroups", err)
	}
}

// wantBackupPressAnsweredAndCardClosed checks that one press was answered, that the buttons of
// its card were removed and that one report was sent.
func wantBackupPressAnsweredAndCardClosed(t *testing.T, client *moduleBotClient) {
	t.Helper()
	if got := len(client.callsFor("answerCallbackQuery")); got != 1 {
		t.Errorf("answerCallbackQuery calls = %d, want 1: the button keeps spinning", got)
	}
	closes := client.callsFor("editMessageReplyMarkup")
	if len(closes) != 1 {
		t.Fatalf("editMessageReplyMarkup calls = %d, want 1: the card keeps its buttons", len(closes))
	}
	if got := fmt.Sprint(closes[0].Params["message_id"]); got != strconv.Itoa(backupConfirmCardID) {
		t.Errorf("closed message %s, want the confirm card %d", got, backupConfirmCardID)
	}
	if got := len(client.callsFor("sendMessage")); got != 1 {
		t.Errorf("sendMessage calls = %d, want the one report", got)
	}
}

type backupCooldownCase struct {
	name    string
	action  string
	acquire func(int64) (bool, time.Duration)
	release func(int64)
}

func backupCooldownCases() []backupCooldownCase {
	limiter := ratelimit.GetBackupRateLimiter()
	return []backupCooldownCase{
		{"import", backupActionConfirmImport, limiter.AcquireImport, limiter.ReleaseImport},
		{"reset", backupActionConfirmReset, limiter.AcquireReset, limiter.ReleaseReset},
	}
}

// takeBackupCooldown takes the cooldown the way /import and /reset do before they post a card,
// and fails the test when the limiter does not hold it.
func takeBackupCooldown(t *testing.T, tc backupCooldownCase, chatID int64) {
	t.Helper()
	t.Cleanup(func() { tc.release(chatID) })
	if ok, _ := tc.acquire(chatID); !ok {
		t.Fatalf("could not take the %s cooldown of a fresh chat", tc.name)
	}
	if ok, _ := tc.acquire(chatID); ok {
		t.Fatalf("the %s cooldown is not held after it was taken", tc.name)
	}
}

// TestBackupConfirmAfterRestartGivesCooldownBack pins review B29: the pending import or reset
// behind a confirm card lives in process memory. A press on a card an earlier run posted finds
// nothing, so it must be answered, close the card, say the request expired, and give back the
// cooldown the command took, or the owner is told to start again and then refused.
func TestBackupConfirmAfterRestartGivesCooldownBack(t *testing.T) {
	for _, tc := range backupCooldownCases() {
		t.Run(tc.name, func(t *testing.T) {
			client := newModuleBotClient()
			bot := newModuleTestBot(client)
			chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Restarted Backup Chat"}
			takeBackupCooldown(t, tc, chat.Id)

			// The card was posted a minute ago, and the bot restarted after that.
			now := time.Now()
			setBackupStartedAt(t, now)
			pressBackupConfirmCard(t, bot, chat, tc.action, "0123456789abcdef", now.Add(-time.Minute))

			wantBackupPressAnsweredAndCardClosed(t, client)
			if ok, _ := tc.acquire(chat.Id); !ok {
				t.Fatalf("the %s cooldown was not given back after the restart lost the pending request", tc.name)
			}
		})
	}
}

// TestBackupConfirmKeepsCooldownOfThisRun pins the other side of review B29: a press that finds
// nothing for any other reason (a card of this run that was already used or cancelled, a card
// older than the pending lifetime, a card replaced by a newer one) keeps the cooldown, so a
// second press cannot be used to skip it.
func TestBackupConfirmKeepsCooldownOfThisRun(t *testing.T) {
	now := time.Now()
	for _, tc := range backupCooldownCases() {
		for _, press := range []struct {
			name      string
			started   time.Time
			posted    time.Time
			newerCard bool
		}{
			{name: "card of this run", started: now.Add(-time.Hour), posted: now.Add(-time.Minute)},
			{name: "card older than the pending lifetime", started: now, posted: now.Add(-pendingBackupTTL - time.Minute)},
			{name: "card replaced by a newer one", started: now, posted: now.Add(-time.Minute), newerCard: true},
		} {
			t.Run(tc.name+"/"+press.name, func(t *testing.T) {
				client := newModuleBotClient()
				bot := newModuleTestBot(client)
				chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Backup Cooldown Chat"}
				takeBackupCooldown(t, tc, chat.Id)
				if press.newerCard {
					var newer string
					var err error
					if tc.action == backupActionConfirmImport {
						newer, err = storePendingImport(chat.Id, nil, []string{"rules"})
					} else {
						newer, err = storePendingReset(chat.Id, []string{"rules"})
					}
					if err != nil {
						t.Fatalf("store the newer pending card: %v", err)
					}
					t.Cleanup(func() {
						discardPendingImport(chat.Id, newer)
						discardPendingReset(chat.Id, newer)
					})
				}

				setBackupStartedAt(t, press.started)
				pressBackupConfirmCard(t, bot, chat, tc.action, "0123456789abcdef", press.posted)

				wantBackupPressAnsweredAndCardClosed(t, client)
				if ok, _ := tc.acquire(chat.Id); ok {
					t.Fatalf("the %s cooldown was given back for a %s", tc.name, press.name)
				}
			})
		}
	}
}

// TestBackupConfirmPressIsAnsweredAndCardClosed pins review B29 for a press that works: the
// reset runs, the press is answered, the card loses its buttons and the report is sent once.
func TestBackupConfirmPressIsAnsweredAndCardClosed(t *testing.T) {
	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Backup Press Chat"}
	if err := chats.EnsureChatInDb(chat.Id, chat.Title); err != nil {
		t.Fatalf("EnsureChatInDb() error = %v", err)
	}
	if err := rules.SetChatRules(chat.Id, "rules before reset"); err != nil {
		t.Fatalf("SetChatRules() error = %v", err)
	}
	token, err := storePendingReset(chat.Id, []string{"rules"})
	if err != nil {
		t.Fatalf("storePendingReset() error = %v", err)
	}
	t.Cleanup(func() { discardPendingReset(chat.Id, token) })

	pressBackupConfirmCard(t, bot, chat, backupActionConfirmReset, token, time.Now())

	if got := rules.GetChatRulesInfo(chat.Id).Rules; got != "" {
		t.Fatalf("rules after the confirmed reset = %q, want none", got)
	}
	wantBackupPressAnsweredAndCardClosed(t, client)
	if discardPendingReset(chat.Id, token) {
		t.Fatal("the pending reset is still there after its confirm press")
	}
}
