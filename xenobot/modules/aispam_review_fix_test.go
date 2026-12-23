//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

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
