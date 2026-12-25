//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/PaulSonOfLars/gotgbot/v2"
)

// chatMemberClient answers getChatMember per chat and user from members ("<chat>:<user>", chat 0
// for any chat); an entry is the whole member object, or "" for a failed call. Everything else goes
// to the module test client.
type chatMemberClient struct {
	*moduleBotClient
	members map[string]string
	// chats answers getChat for one chat ID the same way.
	chats map[string]string
}

func newChatMemberClient() *chatMemberClient {
	return &chatMemberClient{moduleBotClient: newModuleBotClient(), members: map[string]string{}, chats: map[string]string{}}
}

func (c *chatMemberClient) set(chatID, userID int64, status, rights string) {
	if rights != "" {
		rights = "," + rights
	}
	c.members[fmt.Sprintf("%d:%d", chatID, userID)] = fmt.Sprintf(
		`{"status":%q,"user":{"id":%d,"is_bot":false,"first_name":"User %d"}%s}`, status, userID, userID, rights)
}

func (c *chatMemberClient) bot() *gotgbot.Bot {
	b := newModuleTestBot(c.moduleBotClient)
	b.BotClient = c
	return b
}

func (c *chatMemberClient) RequestWithContext(
	ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts,
) (json.RawMessage, error) {
	raw, err := c.moduleBotClient.RequestWithContext(ctx, token, method, params, opts)
	if chat, ok := c.chats[fmt.Sprint(params["chat_id"])]; ok && method == "getChat" {
		if chat == "" {
			return nil, errors.New("telegram unavailable")
		}
		return json.RawMessage(chat), nil
	}
	if method != "getChatMember" {
		return raw, err
	}
	for _, chat := range []any{params["chat_id"], 0} {
		member, ok := c.members[fmt.Sprintf("%v:%v", chat, params["user_id"])]
		if !ok {
			continue
		}
		if member == "" {
			return nil, errors.New("telegram unavailable")
		}
		return json.RawMessage(member), nil
	}
	return raw, err
}
