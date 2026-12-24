//go:build testtools

package modules

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
)

// /unsetlog removes the link its post goes through, so the post is resolved before.
func TestUnsetLogIsStillToldToTheChannel(t *testing.T) {
	env := newSettingsLogEnv(t)
	mreqSwap(t, &logNow, func() time.Time { return logTestAt })
	channelID := settingsLogLink(t, env.chat)
	ctx := newModuleMessageContext(env.bot, env.chat, env.admin, "/unsetlog")
	_ = logChannelsModule.unsetLog(env.bot, ctx)
	if logchannels.Get(env.chat.Id) != nil {
		t.Fatal("the link is still there")
	}
	posts := settingsLogPosts(env, channelID)
	if len(posts) != 1 || !strings.Contains(posts[0], staffMarker("log_l_logchannel")) ||
		!strings.Contains(posts[0], staffMarker("log_w_unlinked")) || strings.Contains(posts[0], strconv.FormatInt(-channelID, 10)) {
		t.Fatalf("posts = %q, want the one unlinked entry without the channel", posts)
	}
}
