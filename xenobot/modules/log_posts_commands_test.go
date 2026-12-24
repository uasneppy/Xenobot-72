//go:build testtools

package modules

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
)

// newCommandLogSite is a golden moderation site whose group has a log channel and a stopped clock.
func newCommandLogSite(t *testing.T) (*botSite, func() []string) {
	t.Helper()
	s := newModerationGoldenSite(t)
	manualRecordsCleanup(t, s.chat.Id)
	channel := uniqueModuleChatID()
	if err := logchannels.Set(s.chat.Id, s.chat.Title, channel); err != nil {
		t.Fatalf("logchannels.Set: %v", err)
	}
	mreqSwap(t, &logNow, func() time.Time { return time.Date(2026, 12, 21, 12, 0, 30, 0, time.UTC) })
	return s, func() []string {
		var posts []string
		for _, c := range s.client.callsFor("sendMessage") {
			if fmt.Sprint(c.Params["chat_id"]) == strconv.FormatInt(channel, 10) {
				posts = append(posts, fmt.Sprint(c.Params["text"]))
			}
		}
		return posts
	}
}

// logPostHas reports whether post holds each line, and the lines in this order.
func logPostHas(post string, lines ...string) bool {
	rest := post + "\n"
	for _, line := range lines {
		i := strings.Index(rest, line+"\n")
		if i < 0 {
			return false
		}
		rest = rest[i+len(line):]
	}
	return true
}

func TestCommandLogPosts(t *testing.T) {
	withRealLocales(t)
	target := moderationGoldenTarget.Id
	who := fmt.Sprintf(`<b>• Хто:</b> <a href="tg://user?id=%d">%s</a> [<code>%d</code>]`,
		botSiteAdmin.Id, botSiteAdmin.FirstName, botSiteAdmin.Id)
	tags := fmt.Sprintf("#id%d #id%d", target, botSiteAdmin.Id)
	for name, tc := range map[string]struct {
		text   string
		reply  bool
		anon   bool
		call   func(*gotgbot.Bot, *ext.Context) error
		lines  []string
		absent []string
	}{
		"ban": {
			text: "/ban spam <b>", reply: true, call: bansModule.ban,
			lines:  []string{"🚷 #BAN", who, "<b>• Причина:</b> spam &lt;b&gt;", "<b>• Команда:</b> <code>/ban</code>", tags},
			absent: []string{"Тривалість", "повідомлення теж"},
		},
		"dban": {
			text: "/dban bad", reply: true, call: bansModule.dBan,
			lines: []string{"🚷 #BAN", who, "<b>• Команда:</b> <code>/dban</code>", "повідомлення теж видалено"},
		},
		"tban": {
			text: "/tban 2h flood", reply: true, call: bansModule.tBan,
			lines: []string{
				"🚷 #BAN", "<b>• Причина:</b> flood", "<b>• Тривалість:</b> " + punishDurationLabel(logTestView(t, "uk").Tr, 7200),
				"<b>• Команда:</b> <code>/tban</code>",
			},
		},
		"sban whose delete failed": {
			text: "/sban", reply: true, call: bansModule.sBan,
			lines: []string{"🚷 #BAN", who, "<b>• Команда:</b> <code>/sban</code>"},
		},
		"an anonymous admin": {
			text: "/kick noise", reply: true, anon: true, call: bansModule.kick,
			lines:  []string{"👢 #KICK", "<b>• Хто:</b> " + logWord(logTestView(t, "uk").Tr, "eventmsg_admin_anon", nil)},
			absent: []string{botSiteAdmin.FirstName, strconv.FormatInt(botSiteAdmin.Id, 10)},
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, posts := newCommandLogSite(t)
			if name == "sban whose delete failed" {
				s.client.errors["deleteMessage"] = &gotgbot.TelegramError{Code: 400, Description: "Bad Request: no rights"}
			}
			ctx := s.commandCtx(tc.text, tc.reply, false)
			if tc.anon {
				markAnonymousActor(ctx)
			}
			_ = tc.call(s.bot, ctx)
			got := posts()
			if len(got) != 1 || !logPostHas(got[0], tc.lines...) {
				t.Fatalf("posts = %q, want %q", got, tc.lines)
			}
			for _, bad := range tc.absent {
				if strings.Contains(got[0], bad) {
					t.Errorf("post holds %q: %q", bad, got[0])
				}
			}
		})
	}

	t.Run("a member who leaves or bans themselves", func(t *testing.T) {
		for command, head := range map[string]string{"kickme": "👢 #KICK", "banme": "🚷 #BAN"} {
			s, posts := newCommandLogSite(t)
			if err := logchannels.SetCategory(s.chat.Id, logchannels.CategoryAdmin, false); err != nil {
				t.Fatal(err)
			}
			ctx := s.commandCtx("/"+command, false, false)
			// The golden site's sender is an admin, whom the command refuses.
			ctx.EffectiveSender.User.Id, ctx.Message.From.Id = 4242, 4242
			call := bansModule.kickme
			if command == "banme" {
				call = bansModule.banme
			}
			_ = call(s.bot, ctx)
			raidPosts.wait()
			got := posts()
			if len(got) != 1 || !logPostHas(got[0], head, "<b>• Команда:</b> <code>/"+command+"</code>", "#id4242") {
				t.Errorf("/%s posts = %q", command, got)
			}
		}
	})

	t.Run("a warn says which of how many", func(t *testing.T) {
		s, posts := newCommandLogSite(t)
		_ = warnsModule.warnUser(s.bot, s.commandCtx("/warn spam", true, false))
		got := posts()
		if len(got) != 1 || !logPostHas(got[0], "⚠️ #WARN", "<b>• Попередження:</b> 1 / 3") {
			t.Fatalf("posts = %q", got)
		}
	})

	t.Run("a refused command posts nothing", func(t *testing.T) {
		s, posts := newCommandLogSite(t)
		s.client.errors["banChatMember"] = &gotgbot.TelegramError{Code: 400, Description: "Bad Request: no"}
		_ = bansModule.ban(s.bot, s.commandCtx("/ban spam", true, false))
		if got := posts(); len(got) != 0 {
			t.Fatalf("posts = %q", got)
		}
	})
}
