//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db/federations"
	"github.com/uasneppy/Xenobot-72/xenobot/db/user"
)

// failingTargetLookup fails getChat of one account and answers everything else.
type failingTargetLookup struct {
	*moduleBotClient
	userID int64
	err    error
}

func (c failingTargetLookup) RequestWithContext(ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts) (json.RawMessage, error) {
	if method == "getChat" && fmt.Sprint(params["chat_id"]) == fmt.Sprint(c.userID) {
		return nil, c.err
	}
	return c.moduleBotClient.RequestWithContext(ctx, token, method, params, opts)
}

// TestUsernameTargetsAreConfirmed: a punishing or restoring command that names its target by a stored
// @username acts only once Telegram says that account still has the name. A target given by ID needs no
// such proof, so a failed lookup never stops it.
func TestUsernameTargetsAreConfirmed(t *testing.T) {
	admin := gotgbot.User{Id: 777000, FirstName: "Telegram"}
	commands := []struct {
		text    string
		handler func(*gotgbot.Bot, *ext.Context) error
		// acts is the request that shows the command went on.
		acts string
	}{
		{"/ban", bansModule.ban, "banChatMember"},
		{"/tban 2d", bansModule.tBan, "banChatMember"},
		{"/kick", bansModule.kick, "unbanChatMember"},
		{"/unban", bansModule.unban, "unbanChatMember"},
		{"/mute", mutesModule.mute, "restrictChatMember"},
		{"/unmute", mutesModule.unmute, "restrictChatMember"},
		{"/warn", warnsModule.warnUser, "sendMessage"},
		{"/rmwarn", warnsModule.removeWarn, "sendMessage"},
		{"/resetwarns", warnsModule.resetWarns, "sendMessage"},
		{"/restrict", bansModule.restrict, "sendMessage"},
		{"/unrestrict", bansModule.unrestrict, "sendMessage"},
	}
	for _, cmd := range commands {
		t.Run(cmd.text, func(t *testing.T) {
			targetID := uniqueLinkOwnerID()
			name := fmt.Sprintf("held%d", targetID)
			if err := user.EnsureUserInDb(targetID, name, "Held"); err != nil {
				t.Fatal(err)
			}
			run := func(target, username string, lookupErr error) (*moduleBotClient, int) {
				client := newModuleBotClient()
				client.responses["getChatMember"] = json.RawMessage(fmt.Sprintf(
					`{"status":"member","user":{"id":%d,"is_bot":false,"first_name":"Held"}}`, targetID))
				client.responses["getChat"] = json.RawMessage(fmt.Sprintf(
					`{"id":%d,"type":"private","first_name":"Held","username":%q}`, targetID, username))
				bot := newModuleTestBot(client)
				if lookupErr != nil {
					bot.BotClient = failingTargetLookup{client, targetID, lookupErr}
				}
				chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Names"}
				parts := []string{cmd.text, target}
				if cmd.text == "/tban 2d" {
					parts = []string{"/tban", target, "2d"}
				}
				text := parts[0]
				for _, p := range parts[1:] {
					text += " " + p
				}
				_ = cmd.handler(bot, newModuleMessageContext(bot, chat, admin, text))
				acted := len(client.callsFor(cmd.acts))
				return client, acted
			}
			refused := func(client *moduleBotClient, acted int, why string) {
				t.Helper()
				want := 0
				if cmd.acts == "sendMessage" {
					want = 1 // the refusal itself
				}
				if acted != want {
					t.Errorf("%s: %s requests = %d, want %d", why, cmd.acts, acted, want)
				}
				if n := len(client.callsFor("sendMessage")); n != 1 {
					t.Errorf("%s: replies = %d, want the refusal", why, n)
				}
			}

			client, acted := run("@"+name, "someone_else", nil)
			refused(client, acted, "the name moved on")
			client, acted = run("@"+name, name, errors.New("unreachable"))
			refused(client, acted, "Telegram did not answer")

			client, acted = run("@"+name, name, nil)
			if acted == 0 {
				t.Errorf("a confirmed name: no %s request", cmd.acts)
			}
			lookups := 0
			for _, call := range client.callsFor("getChat") {
				if fmt.Sprint(call.Params["chat_id"]) == fmt.Sprint(targetID) {
					lookups++
				}
			}
			if lookups != 1 {
				t.Errorf("a confirmed name: the target was looked up %d times, want once", lookups)
			}
			_, acted = run(fmt.Sprint(targetID), name, errors.New("unreachable"))
			if acted == 0 {
				t.Errorf("an ID with a failing lookup: no %s request", cmd.acts)
			}
		})
	}
}

// TestFederationUsernameTargetsAreConfirmed is the same for /fban and /unfban.
func TestFederationUsernameTargetsAreConfirmed(t *testing.T) {
	owner := gotgbot.User{Id: uniquePositiveUserID(), FirstName: "Owner"}
	fed, err := federations.CreateFederation(owner.Id, "Name Fed")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = federations.DeleteFederation(fed.FedID) })
	targetID := uniqueLinkOwnerID()
	name := fmt.Sprintf("fed%d", targetID)
	if err := user.EnsureUserInDb(targetID, name, "Held"); err != nil {
		t.Fatal(err)
	}
	pm := gotgbot.Chat{Id: owner.Id, Type: "private", FirstName: "Owner"}
	run := func(handler func(*gotgbot.Bot, *ext.Context) error, command, username string) {
		client := newModuleBotClient()
		client.responses["getChat"] = json.RawMessage(fmt.Sprintf(`{"id":%d,"type":"private","username":%q}`, targetID, username))
		bot := newModuleTestBot(client)
		_ = handler(bot, newModuleMessageContext(bot, pm, owner, command+" @"+name+" spam"))
	}

	run(federationsModule.fban, "/fban", "someone_else")
	if federations.GetFedBan(fed.FedID, targetID) != nil {
		t.Fatal("banned on a name that moved on")
	}
	run(federationsModule.fban, "/fban", name)
	if federations.GetFedBan(fed.FedID, targetID) == nil {
		t.Fatal("a confirmed name was not banned")
	}
	run(federationsModule.unfban, "/unfban", "someone_else")
	if federations.GetFedBan(fed.FedID, targetID) == nil {
		t.Fatal("unbanned on a name that moved on")
	}
}
