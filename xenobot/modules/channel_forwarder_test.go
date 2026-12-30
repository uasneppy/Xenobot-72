//go:build testtools

package modules

import (
	"strconv"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
)

// channelForwarderCases are the forwarders of a channel's marked post, all of them administrators of
// the group with change info, by what they are in the channel.
var channelForwarderCases = map[string]struct {
	status, rights string
	failed         bool
	binds          bool
}{
	"not in the channel":          {status: "left"},
	"a subscriber":                {status: "member"},
	"an admin who may not post":   {status: "administrator", rights: `"can_post_messages":false`},
	"the channel cannot be asked": {failed: true},
	"an admin who may post":       {status: "administrator", rights: `"can_post_messages":true`, binds: true},
	"the creator":                 {status: "creator", binds: true},
}

func setChannelForwarder(client *chatMemberClient, group, channel int64, user gotgbot.User, status, rights string, failed bool) {
	client.set(group, user.Id, "administrator", `"can_change_info":true`)
	client.set(channel, user.Id, status, rights)
	if failed {
		client.members[strings.Join([]string{strconv.FormatInt(channel, 10), strconv.FormatInt(user.Id, 10)}, ":")] = ""
	}
	client.responses["getChatAdministrators"] = []byte(`[{"status":"administrator","user":{"id":` + strconv.FormatInt(user.Id, 10) +
		`,"is_bot":false,"first_name":"Admin"},"can_change_info":true}]`)
}

// Whoever sees a channel's /setlog post cannot give that channel to a group of their own.
func TestSetLogForwarderMustRunTheChannel(t *testing.T) {
	withRealLocales(t)
	for name, tc := range channelForwarderCases {
		t.Run(name, func(t *testing.T) {
			env := newSetLogFlowEnv(t)
			client := newChatMemberClient()
			env.bot, env.client = client.bot(), client.moduleBotClient
			admin := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Admin"}
			setChannelForwarder(client, env.group.Id, env.channel.Id, admin, tc.status, tc.rights, tc.failed)
			post := channelPostUpdate(env.channel, "/setlog")
			env.process(post)
			env.process(forwardedPostUpdate(env.group, admin, post, post.ChannelPost.MessageId))
			if got := env.boundChannel() == env.channel.Id; got != tc.binds {
				t.Fatalf("bound = %v, want %v", got, tc.binds)
			}
			if tc.binds {
				return
			}
			if got, want := flowLastText(env.client, env.group.Id), ukText(t, "channel_link_not_admin"); got != want {
				t.Fatalf("reply = %q, want %q", got, want)
			}
			if _, ok := peekPendingMarker(setlogPendingKey(env.channel.Id, post.ChannelPost.MessageId)); !ok {
				t.Fatal("a refused forward used up the marker")
			}
		})
	}
}

func TestSetArchiveForwarderMustRunTheChannel(t *testing.T) {
	defer raidPosts.wait()
	for name, tc := range channelForwarderCases {
		t.Run(name, func(t *testing.T) {
			defer raidPosts.wait()
			env := newArchiveCommandEnv(t)
			client := newChatMemberClient()
			env.bot = client.bot()
			client.set(env.channel.Id, env.bot.Id, "administrator", `"can_post_messages":true`)
			admin := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Admin"}
			setChannelForwarder(client, env.group.Id, env.channel.Id, admin, tc.status, tc.rights, tc.failed)
			post := channelPostUpdate(env.channel, "/setarchive")
			env.process(post)
			env.process(forwardedPostUpdate(env.group, admin, post, post.ChannelPost.MessageId))
			if got := env.settings(env.group.Id).ArchiveChatID == env.channel.Id; got != tc.binds {
				t.Fatalf("bound = %v, want %v", got, tc.binds)
			}
			if _, ok := peekPendingMarker(setarchivePendingKey(env.channel.Id, post.ChannelPost.MessageId)); ok == tc.binds {
				t.Fatalf("marker left = %v, bound = %v", ok, tc.binds)
			}
		})
	}
}

// The channel that loses a group's log is told, even with the settings category off, and message
// texts do not follow the log to a channel with other readers.
func TestSetLogMoveIsToldInTheOldChannel(t *testing.T) {
	withRealLocales(t)
	env := newSetLogFlowEnv(t)
	oldChannel := uniqueModuleChatID()
	if err := logchannels.Set(env.group.Id, env.group.Title, oldChannel); err != nil {
		t.Fatalf("logchannels.Set: %v", err)
	}
	for category, on := range map[string]bool{logchannels.CategorySettings: false, logchannels.CategoryMessages: true} {
		if err := logchannels.SetCategory(env.group.Id, category, on); err != nil {
			t.Fatalf("SetCategory(%s): %v", category, err)
		}
	}
	link := func() {
		post := channelPostUpdate(env.channel, "/setlog")
		env.process(post)
		env.process(forwardedPostUpdate(env.group, env.admin, post, post.ChannelPost.MessageId))
	}
	link()
	if got := env.boundChannel(); got != env.channel.Id {
		t.Fatalf("log channel = %d, want %d", got, env.channel.Id)
	}
	told := flowSentTexts(env.client, oldChannel)
	if len(told) != 1 || !strings.Contains(told[0], ukText(t, "log_w_moved")) {
		t.Fatalf("posts in the old channel = %q, want that the log moved", told)
	}
	if logchannels.Get(env.group.Id).CatMessages {
		t.Fatal("message texts went on to the new channel")
	}
	link()
	if told := flowSentTexts(env.client, oldChannel); len(told) != 1 {
		t.Fatalf("linking the same channel again told the old one: %q", told)
	}
}
