//go:build testtools

package modules

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/captcha"
)

// TestCaptchaLeavesRejoinerRestrictionAlone pins MAL-01: a restriction survives a leave, so a
// member an admin muted can rejoin and meet the captcha. The captcha must not mute them and must
// never unmute them (a pass and a rollback write the group's defaults), so a joiner whose live
// record is restricted below the defaults by someone else gets no challenge and no restrict call.
// A joiner under the captcha's own failure mute, and a plain joiner, still get the challenge.
func TestCaptchaLeavesRejoinerRestrictionAlone(t *testing.T) {
	cases := []struct {
		name          string
		live          func(chatID, userID int64) string
		wantChallenge bool
		wantErr       bool
	}{
		{
			name: "muted by an admin for good",
			live: func(_, userID int64) string {
				return fmt.Sprintf(`{"status":"restricted","user":{"id":%d,"is_bot":false,"first_name":"Alice"},"is_member":true,"can_send_messages":false,"until_date":0}`, userID)
			},
		},
		{
			name: "restricted from media for a week",
			live: func(_, userID int64) string {
				return fmt.Sprintf(`{"status":"restricted","user":{"id":%d,"is_bot":false,"first_name":"Alice"},"is_member":true,"can_send_messages":true,"can_send_photos":false,"until_date":%d}`,
					userID, time.Now().Add(7*24*time.Hour).Unix())
			},
		},
		{
			name: "under the captcha's own failure mute",
			live: func(chatID, userID int64) string {
				marker := time.Now().Add(time.Hour).Unix()
				if err := captcha.CreateMutedUserWithMarker(userID, chatID, time.Unix(marker, 0), marker); err != nil {
					t.Fatalf("CreateMutedUserWithMarker() error = %v", err)
				}
				return fmt.Sprintf(`{"status":"restricted","user":{"id":%d,"is_bot":false,"first_name":"Alice"},"is_member":true,"can_send_messages":false,"until_date":%d}`, userID, marker)
			},
			wantChallenge: true,
		},
		{
			name: "a plain joiner",
			live: func(_, userID int64) string {
				return fmt.Sprintf(`{"status":"member","user":{"id":%d,"is_bot":false,"first_name":"Alice"}}`, userID)
			},
			wantChallenge: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			chat, client, bot := greetOnceSetup(t)
			selfDestructCaptchaCleanup(t, chat.Id)
			member := gotgbot.User{Id: 4242, FirstName: "Alice"}
			t.Cleanup(func() { _ = captcha.DeleteMutedUser(member.Id, chat.Id) })
			if err := captcha.SetCaptchaEnabled(chat.Id, true); err != nil {
				t.Fatalf("SetCaptchaEnabled() error = %v", err)
			}
			client.responses["getChat"] = json.RawMessage(fmt.Sprintf(
				`{"id":%d,"type":"supergroup","title":"Greeting Chat","permissions":{"can_send_messages":true,"can_send_photos":true,"can_send_videos":true}}`, chat.Id))
			client.responses["getChatMember"] = json.RawMessage(tc.live(chat.Id, member.Id))

			greetOnceJoin(t, bot, chat, member)

			attempt, err := captcha.GetCaptchaAttempt(member.Id, chat.Id)
			if err != nil {
				t.Fatalf("GetCaptchaAttempt() error = %v", err)
			}
			if (attempt != nil) != tc.wantChallenge {
				t.Fatalf("captcha attempt = %+v, want a challenge %v", attempt, tc.wantChallenge)
			}
			restricts := len(callsForUser(client, "restrictChatMember", member.Id))
			if !tc.wantChallenge && restricts != 0 {
				t.Fatalf("restrictChatMember calls = %d, want none over someone else's restriction", restricts)
			}
			if tc.wantChallenge && restricts != 1 {
				t.Fatalf("restrictChatMember calls = %d, want the challenge mute", restricts)
			}
		})
	}
}

// TestCaptchaRejoinerRestrictionUnknownFailsClosed pins MAL-01's failure direction: when the
// group's defaults cannot be read, a restricted joiner is neither muted nor unmuted.
func TestCaptchaRejoinerRestrictionUnknownFailsClosed(t *testing.T) {
	chat, client, bot := greetOnceSetup(t)
	selfDestructCaptchaCleanup(t, chat.Id)
	member := gotgbot.User{Id: 4242, FirstName: "Alice"}
	if err := captcha.SetCaptchaEnabled(chat.Id, true); err != nil {
		t.Fatalf("SetCaptchaEnabled() error = %v", err)
	}
	client.responses["getChatMember"] = json.RawMessage(fmt.Sprintf(
		`{"status":"restricted","user":{"id":%d,"is_bot":false,"first_name":"Alice"},"is_member":true,"can_send_messages":false,"until_date":0}`, member.Id))
	client.errors["getChat"] = &gotgbot.TelegramError{Code: 502, Description: "Bad Gateway"}

	_ = greetOnceJoinErr(bot, chat, member)

	if got := len(callsForUser(client, "restrictChatMember", member.Id)); got != 0 {
		t.Fatalf("restrictChatMember calls = %d, want none while the restriction's owner is unknown", got)
	}
	if attempt, err := captcha.GetCaptchaAttempt(member.Id, chat.Id); err != nil || attempt != nil {
		t.Fatalf("captcha attempt = %+v, %v; want none", attempt, err)
	}
}
