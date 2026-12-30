//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/blacklists"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

// TestAISpamDoubtSpamAlreadyGone: Spam on a message somebody else has deleted meanwhile marks the text and
// says the message is gone, and puts no deletion on the admin's record.
func TestAISpamDoubtSpamAlreadyGone(t *testing.T) {
	e := newReviewEnv(t)
	row, post := e.doubt(t, gotgbot.Message{Text: "look at t.me/somewhere for the prices"})
	e.failMethod("deleteMessage", &gotgbot.TelegramError{Method: "deleteMessage", Code: 400, Description: "Bad Request: message to delete not found"})
	answer := e.press(t, e.admin, e.logChat(), post.Params["reply_markup"], spamData(spamRight, row.ID))
	if answer != "Marked as spam. The message is gone from the group." {
		t.Errorf("answer = %q", answer)
	}
	if rows := e.records(t); len(rows) != 0 {
		t.Errorf("a deletion the admin did not make is recorded: %+v", rows)
	}
}

// TestAISpamDoubtOfARemovedMessage: a message another rule of the group takes away while the provider is
// asked is not reported as left in the group.
func TestAISpamDoubtOfARemovedMessage(t *testing.T) {
	defer raidPosts.wait()
	for _, mode := range []aispam.Mode{aispam.ModeOn, aispam.ModePractice} {
		t.Run(fmt.Sprint(mode), func(t *testing.T) {
			defer raidPosts.wait()
			e := newReviewEnv(t)
			e.mode(t, mode)
			LoadBlacklists(e.dispatcher)
			if err := blacklists.AddBlacklist(e.chat.Id, "casino"); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = blacklists.RemoveAllBlacklist(e.chat.Id) })
			// The provider answers when the update is over, as it does in life.
			release := make(chan struct{})
			withAISpamJevServer(t, func(w http.ResponseWriter, _ *http.Request) {
				<-release
				_, _ = fmt.Fprint(w, aispamDecisionBody(0.7, "scam"))
			})
			post := func(text string) {
				e.nextID++
				msg := gotgbot.Message{MessageId: e.nextID, Chat: e.chat, From: &e.member, Date: time.Now().Unix(), Text: text}
				aispamProcessRawUpdate(t, e.dispatcher, e.bot, &gotgbot.Update{UpdateId: uniqueLinkOwnerID(), Message: &msg})
			}
			post("the best casino is at t.me/somewhere today")
			post("the best prices are at t.me/somewhere today")
			close(release)
			waitAISpamChecks()
			if rows := e.doubts(t); len(rows) != 1 || rows[0].MessageID != e.nextID {
				t.Errorf("doubts = %+v, want the message that stayed alone", rows)
			}
		})
	}
}

// TestSettingsAISpamReviewTextIsNoLink: nothing a spammer wrote can be tapped in the list, as in the log post: a
// link of a scam, a command of this bot, or a name that is a link.
func TestSettingsAISpamReviewTextIsNoLink(t *testing.T) {
	e := newASReviewEnv(t)
	if err := db.DB.Model(&models.User{}).Where("user_id = ?", e.member.Id).Update("name", "t.me/win").Error; err != nil {
		t.Fatal(err)
	}
	e.aiDeletion(t, "/aispam off t.me/scam & more")
	settingsASPress(e.settingsEnv, e.owner, "a", settingsActASReview, "v", "1")
	text, _ := e.lastEdit(e.owner.Id, settingsASMsgID)
	for _, want := range []string{"<code>/aispam off t.me/scam &amp; more</code>", fmt.Sprintf(`<a href="tg://user?id=%d">t.me/win</a>`, e.member.Id)} {
		if !strings.Contains(text, want) {
			t.Errorf("list = %q, want %q in it", text, want)
		}
	}
}

// spamTargetClient fails the lookups a test names, getChatMember for one user alone.
type spamTargetClient struct {
	gotgbot.BotClient
	user string
	fail []string
}

func (c spamTargetClient) RequestWithContext(ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts) (json.RawMessage, error) {
	if slices.Contains(c.fail, method) && (method != "getChatMember" || fmt.Sprint(params["user_id"]) == c.user) {
		return nil, &gotgbot.TelegramError{Method: method, Code: 502, Description: "Bad Gateway"}
	}
	return c.BotClient.RequestWithContext(ctx, token, method, params, opts)
}

// TestAISpamDoubtSpamUnknownMember: Spam deletes nothing while nobody can say whether the member became an
// administrator, and the question stays open.
func TestAISpamDoubtSpamUnknownMember(t *testing.T) {
	e := newReviewEnv(t)
	row, post := e.doubt(t, gotgbot.Message{Text: "look at t.me/somewhere for the prices"})
	e.makeAdmin(t, e.member)
	for name, tc := range map[string]struct {
		fail []string
		want string
	}{
		"the administrator list is out of reach": {[]string{"getChat", "getChatAdministrators"}, "This is not available."},
		"the member is out of reach":             {[]string{"getChatMember", "getChat", "getChatAdministrators"}, "I could not do that just now. Try again."},
	} {
		cache.InvalidateAdminCache(e.chat.Id)
		e.bot.BotClient = spamTargetClient{BotClient: e.client, user: fmt.Sprint(e.member.Id), fail: tc.fail}
		if got := e.press(t, e.admin, e.logChat(), post.Params["reply_markup"], spamData(spamRight, row.ID)); got != tc.want {
			t.Errorf("%s: answer = %q, want %q", name, got, tc.want)
		}
		if stored, err := modrecords.Get(context.Background(), row.ID); err != nil || stored.CorrectedAt != nil || e.wasDeleted(row.MessageID) {
			t.Errorf("%s: record = %+v, %v, deleted %v, want nothing changed", name, stored, err, e.wasDeleted(row.MessageID))
		}
	}
}

// TestSettingsAISpamReviewDoubleTap: a second tap on a number finds the message already shown and refuses
// nothing.
func TestSettingsAISpamReviewDoubleTap(t *testing.T) {
	e := newASReviewEnv(t)
	id := e.aiDeletion(t, "a text of a member")
	e.fake.script("editMessageText", e.owner.Id, nil, &gotgbot.TelegramError{
		Method: "editMessageText", Code: 400, Description: "Bad Request: message is not modified: specified new message content is exactly the same",
	})
	for range 2 {
		e.pressRaw(settingsPrivateChat(e.owner), e.owner, settingsASMsgID, spamData(spamLook, id))
		if answer, alert := e.lastAnswer(); answer != "" || alert {
			t.Errorf("answered %q, alert %v, want a silent answer", answer, alert)
		}
	}
}

// TestAISpamRemovedBotRaisesNoAlarm: a deletion refused because the bot is no longer in the group is no missing
// right, so nobody is asked to make it an admin.
func TestAISpamRemovedBotRaisesNoAlarm(t *testing.T) {
	e := newRightEnv(t)
	e.client.mu.Lock()
	e.client.members[fmt.Sprint(e.bot.Id)] = memberJSON(e.bot.User, "kicked")
	e.client.mu.Unlock()
	e.failMethod("deleteMessage", &gotgbot.TelegramError{Method: "deleteMessage", Code: 403, Description: "Forbidden: bot was kicked from the supergroup chat"})
	e.write(t, "easy money for all, write me")
	if e.alarms() != 0 {
		t.Error("an alarm about a group the bot was removed from")
	}
}
