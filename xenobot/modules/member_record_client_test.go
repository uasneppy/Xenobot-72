package modules

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/PaulSonOfLars/gotgbot/v2"
)

// memberRecordClient answers getChatMember of the listed users with the record given for them, and hands
// every request, those included, to the client it wraps, which records it.
type memberRecordClient struct {
	gotgbot.BotClient
	records map[int64]string
}

func (c memberRecordClient) RequestWithContext(ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts) (json.RawMessage, error) {
	response, err := c.BotClient.RequestWithContext(ctx, token, method, params, opts)
	if err != nil || method != "getChatMember" {
		return response, err
	}
	for id, record := range c.records {
		if fmt.Sprint(params["user_id"]) == fmt.Sprint(id) {
			return json.RawMessage(record), nil
		}
	}
	return response, nil
}

// deletedIDs are the messages the bot asked Telegram to delete, one by one or many at once.
func deletedIDs(client *moduleBotClient) map[int64]bool {
	deleted := map[int64]bool{}
	for _, call := range client.callsFor("deleteMessage") {
		id, _ := call.Params["message_id"].(int64)
		deleted[id] = true
	}
	for _, call := range client.callsFor("deleteMessages") {
		ids, _ := call.Params["message_ids"].([]int64)
		for _, id := range ids {
			deleted[id] = true
		}
	}
	return deleted
}
