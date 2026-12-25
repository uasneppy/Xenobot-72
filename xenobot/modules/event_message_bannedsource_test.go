//go:build testtools

package modules

import (
	"fmt"
	"html"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db/deletion"
	"github.com/uasneppy/Xenobot-72/xenobot/db/eventmsg"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// The {bannedsource} placeholder: the name of the blocked source a forward came from, filled only in
// the messages the forward blocklist raises (the punishment notice, the deletion notice, and the warn
// and warn limit messages of its warn action) and empty in every other message.

// bannedSourceTitle is a source title that must be escaped, and bannedSourceShown the way a message
// shows it.
const bannedSourceTitle, bannedSourceShown = "News & <Views>", "News &amp; &lt;Views&gt;"

// bannedSourceForward is the target's message 101 in the site's chat, forwarded from a channel with
// the title and the username.
func bannedSourceForward(s *botSite, title, username string) *ext.Context {
	ctx := noticeGoldenMessage(s, 101, "forwarded post", false)
	ctx.EffectiveMessage.ForwardOrigin = gotgbot.MessageOriginChannel{
		Date: 1, Chat: gotgbot.Chat{Id: -1001234567890, Type: "channel", Title: title, Username: username}, MessageId: 5,
	}
	return ctx
}

func TestForwardBlockSourceName(t *testing.T) {
	withModerationGoldenLocales(t)
	tr := i18n.MustNewTranslator("uk")
	unknown, _ := tr.GetString("eventmsg_bannedsource_unknown")
	if strings.TrimSpace(unknown) == "" {
		t.Fatal("eventmsg_bannedsource_unknown is empty")
	}
	channel := func(title, username string) *gotgbot.Message {
		return &gotgbot.Message{ForwardOrigin: gotgbot.MessageOriginChannel{
			Chat: gotgbot.Chat{Id: -1001, Type: "channel", Title: title, Username: username},
		}}
	}
	long := strings.Repeat("я", forwardBlockSourceNameMaxUnits+10)
	cases := []struct {
		name string
		msg  *gotgbot.Message
		want string
	}{
		{"a channel's title, unescaped", channel(bannedSourceTitle, "news"), bannedSourceTitle},
		{"an anonymous admin's group", &gotgbot.Message{ForwardOrigin: gotgbot.MessageOriginChat{
			SenderChat: gotgbot.Chat{Id: -1002, Type: "supergroup", Title: "Other Group"},
		}}, "Other Group"},
		{"line breaks, runs of spaces and bidi controls go", channel(" News\n\u202e  Daily\u200f ", ""), "News Daily"},
		{"a long title is cut at the cap", channel(long, ""), strings.Repeat("я", forwardBlockSourceNameMaxUnits)},
		{"an emoji title is cut at the cap in UTF-16 units", channel(strings.Repeat("\U0001F98A", 100), ""), strings.Repeat("\U0001F98A", forwardBlockSourceNameMaxUnits/2)},
		{"the cut never splits a character", channel("a"+strings.Repeat("\U0001F98A", 100), ""), "a" + strings.Repeat("\U0001F98A", forwardBlockSourceNameMaxUnits/2-1)},
		{"no title shows the username", channel(" \u200f ", "news_daily"), "@news_daily"},
		{"no title and no username shows the phrase", channel("", ""), unknown},
		{"a forward from a user shows the phrase", &gotgbot.Message{ForwardOrigin: gotgbot.MessageOriginUser{
			SenderUser: gotgbot.User{Id: 5, FirstName: "Someone"},
		}}, unknown},
		{"no forward shows the phrase", &gotgbot.Message{}, unknown},
		{"no message shows the phrase", nil, unknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := forwardBlockSourceName(tr, tc.msg)
			if got != tc.want {
				t.Fatalf("forwardBlockSourceName = %q, want %q", got, tc.want)
			}
			// The edit check counts {bannedsource} at this many UTF-16 units on its worst-case pass.
			if units := len(utf16.Encode([]rune(got))); units > forwardBlockSourceNameMaxUnits {
				t.Fatalf("forwardBlockSourceName is %d UTF-16 units, cap %d", units, forwardBlockSourceNameMaxUnits)
			}
		})
	}
}

func TestBannedSourcePlaceholder(t *testing.T) {
	withModerationGoldenLocales(t)
	tr := i18n.MustNewTranslator("uk")
	const replyToForward = `{"allow_sending_without_reply":true,"message_id":101}`

	t.Run("punishment notice", func(t *testing.T) {
		s := newNoticeGoldenSite(t, deletion.KindBotAuto)
		eventMsgStore(t, s.chat.Id, eventmsg.EventForwardBlock, "{mention} {action}: {bannedsource}")
		if err := forwardBlockKick(s.bot, bannedSourceForward(s, bannedSourceTitle, "news"), noticeGoldenTarget.Id); err != nil {
			t.Fatalf("forwardBlockKick error = %v", err)
		}
		eventMsgAutoPunishedFirst(t, s, "unbanChatMember")
		eventMsgAutoCustom(t, s, "@ann_lee "+eventActionWord(tr, "kick")+": "+bannedSourceShown, nil, "", deletion.KindBotAuto)
	})

	t.Run("deletion notice", func(t *testing.T) {
		s := newNoticeGoldenSite(t, deletion.KindBotAuto)
		eventMsgStore(t, s.chat.Id, eventmsg.EventForwardDelete, "{mention} {action}: {bannedsource}")
		if err := forwardDeleteNotice(s.bot, bannedSourceForward(s, bannedSourceTitle, "news"), noticeGoldenTarget.Id); err != nil {
			t.Fatalf("forwardDeleteNotice error = %v", err)
		}
		eventMsgAutoCustom(t, s, "@ann_lee "+eventActionWord(tr, "delete")+": "+bannedSourceShown, nil, "", deletion.KindBotAuto)
	})

	t.Run("warn", func(t *testing.T) {
		s := newNoticeGoldenSite(t, deletion.KindBotAuto)
		eventMsgStore(t, s.chat.Id, eventmsg.EventWarn, "{mention} {count}/{limit}: {bannedsource}")
		ctx := bannedSourceForward(s, bannedSourceTitle, "news")
		if err := forwardBlockWarn(s.bot, ctx, noticeGoldenTarget.Id); err != nil {
			t.Fatalf("forwardBlockWarn error = %v", err)
		}
		sends := s.client.callsFor("sendMessage")
		if len(sends) != 1 {
			t.Fatalf("sendMessage calls = %d, want the one custom warn", len(sends))
		}
		if got, want := rulesCallParams(t, sends[0])["text"], "@ann_lee 1/3: "+bannedSourceShown; got != want {
			t.Fatalf("text = %q, want %q", got, want)
		}
		// The watcher hands the update on, so the name must not stay on it for a later handler's warn.
		if left := bannedSourceOf(ctx); left != "" {
			t.Fatalf("the update still carries the source %q after the warn", left)
		}
	})

	t.Run("warn limit", func(t *testing.T) {
		s := newNoticeGoldenSite(t, deletion.KindBotAuto)
		eventMsgAutoWarnSettings(t, s, 1, "mute")
		eventMsgStore(t, s.chat.Id, eventmsg.EventWarnLimit, "{mention} {action} at {count}/{limit}: {bannedsource}")
		if err := forwardBlockWarn(s.bot, bannedSourceForward(s, bannedSourceTitle, "news"), noticeGoldenTarget.Id); err != nil {
			t.Fatalf("forwardBlockWarn error = %v", err)
		}
		eventMsgAutoPunishedFirst(t, s, "restrictChatMember")
		want := "@ann_lee " + eventActionWord(tr, "mute") + " at 1/1: " + bannedSourceShown
		eventMsgAutoCustom(t, s, want, nil, replyToForward, deletion.KindBotAuto)
	})

	t.Run("a source with no title", func(t *testing.T) {
		unknown, _ := tr.GetString("eventmsg_bannedsource_unknown")
		for name, tc := range map[string]struct{ username, want string }{
			"shows its username":            {"news_daily", "@news_daily"},
			"shows the phrase with no name": {"", html.EscapeString(unknown)},
		} {
			t.Run(name, func(t *testing.T) {
				s := newNoticeGoldenSite(t, deletion.KindBotAuto)
				eventMsgStore(t, s.chat.Id, eventmsg.EventForwardDelete, "[{bannedsource}]")
				if err := forwardDeleteNotice(s.bot, bannedSourceForward(s, "", tc.username), noticeGoldenTarget.Id); err != nil {
					t.Fatalf("forwardDeleteNotice error = %v", err)
				}
				eventMsgAutoCustom(t, s, "["+tc.want+"]", nil, "", deletion.KindBotAuto)
			})
		}
	})

	t.Run("empty in a message no blocked forward raised", func(t *testing.T) {
		t.Run("a blacklist punishment", func(t *testing.T) {
			s := newNoticeGoldenSite(t, deletion.KindBotAuto)
			eventMsgStore(t, s.chat.Id, eventmsg.EventBlacklist, "{mention} [{bannedsource}]")
			noticeGoldenBlacklist(t, s, "mute", false, ext.ContinueGroups)
			eventMsgAutoCustom(t, s, "@ann_lee []", nil, "", deletion.KindBotAuto)
		})
		t.Run("a blacklist warn", func(t *testing.T) {
			s := newNoticeGoldenSite(t, deletion.KindBotAuto)
			eventMsgStore(t, s.chat.Id, eventmsg.EventWarn, "{mention} {count}/{limit} [{bannedsource}]")
			noticeGoldenBlacklist(t, s, "warn", false, ext.EndGroups)
			sends := s.client.callsFor("sendMessage")
			if len(sends) != 1 {
				t.Fatalf("sendMessage calls = %d, want the one custom warn", len(sends))
			}
			if got, want := rulesCallParams(t, sends[0])["text"], "@ann_lee 1/3 []"; got != want {
				t.Fatalf("text = %q, want %q", got, want)
			}
		})
		t.Run("a moderator's warn", func(t *testing.T) {
			s := newNoticeGoldenSite(t, deletion.KindBotManual)
			eventMsgStore(t, s.chat.Id, eventmsg.EventWarn, "{mention} {count}/{limit} [{bannedsource}]")
			noticeGoldenWarn(t, s, warnsModule.warnUser, "/warn spam")
			sends := s.client.callsFor("sendMessage")
			if len(sends) != 1 {
				t.Fatalf("sendMessage calls = %d, want the one custom warn", len(sends))
			}
			if got, want := rulesCallParams(t, sends[0])["text"], "@ann_lee 1/3 []"; got != want {
				t.Fatalf("text = %q, want %q", got, want)
			}
		})
	})

	t.Run("private copy", func(t *testing.T) {
		s := newEventPMAutoSite(t, deletion.KindBotAuto)
		storeEventPM(t, s.chat.Id, eventmsg.EventForwardBlock, "{action}: {bannedsource}", true)
		if err := forwardBlockBan(s.bot, bannedSourceForward(s, bannedSourceTitle, "news"), noticeGoldenTarget.Id); err != nil {
			t.Fatalf("forwardBlockBan error = %v", err)
		}
		eventPMAutoWant(t, s, eventPMFrom("Bot Site Chat")+eventActionWord(tr, "ban")+": "+bannedSourceShown)
	})
}

// TestBannedSourceThroughWatcher runs real forwards of the listed source through the dispatcher: the
// stored text names the source where it has {bannedsource}, and never the Staff Group or an ID.
func TestBannedSourceThroughWatcher(t *testing.T) {
	// The staff environment installs its own locale, so the words come from it.
	shown := html.EscapeString(fwdSourceTitle)
	cases := []struct {
		action string
		event  string
		method string // the punishment call; empty for none
	}{
		{"none", eventmsg.EventForwardDelete, ""},
		{"mute", eventmsg.EventForwardBlock, "restrictChatMember"},
		{"ban", eventmsg.EventForwardBlock, "banChatMember"},
		{"warn", eventmsg.EventWarn, ""},
	}
	for _, tc := range cases {
		t.Run(tc.action, func(t *testing.T) {
			env := newFwdWatchEnv(t, tc.action)
			eventMsgStore(t, env.group, tc.event, eventMsgAutoEveryPlaceholder+"|{bannedsource}")
			member := env.member()
			forwarded := env.forward(member)
			if ids := env.deletedIDs(); len(ids) != 1 || ids[0] != forwarded.MessageId {
				t.Fatalf("deleted messages = %v, want the forward %d", ids, forwarded.MessageId)
			}
			if tc.method != "" {
				if calls := env.callsTo(tc.method, env.group); len(calls) != 1 {
					t.Fatalf("%s calls = %d, want the one punishment", tc.method, len(calls))
				}
			}
			sent := env.fake.sentTo(env.group)
			if len(sent) != 1 {
				t.Fatalf("messages sent to the linked group = %d, want the one custom message", len(sent))
			}
			text := fmt.Sprint(sent[0].Params["text"])
			if !strings.Contains(text, "|"+fmt.Sprint(member.Id)+"|"+env.groupChat.Title+"|") {
				t.Fatalf("text = %q, want the stored text filled for the member and the group", text)
			}
			if !strings.HasSuffix(text, "|"+shown) {
				t.Fatalf("text = %q, want it to end with the source name %q", text, shown)
			}
			if strings.Count(text, "Blocked") != 1 {
				t.Fatalf("text = %q, want the source named once, by {bannedsource} alone", text)
			}
			for _, forbidden := range []string{"Staff HQ", fmt.Sprint(env.source), fmt.Sprint(env.staffChat)} {
				if strings.Contains(text, forbidden) {
					t.Fatalf("the message names %q: %q", forbidden, text)
				}
			}
		})
	}
}
