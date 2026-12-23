//go:build testtools

package modules

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modtuning"
	"github.com/uasneppy/Xenobot-72/xenobot/db/warns"
)

// manualRows renders the chat's stored rows about target, oldest first, as
// "action source kind actor".
func manualRows(t *testing.T, chatID, target int64) ([]modrecords.Record, []string) {
	t.Helper()
	rows, err := modrecords.ListForTarget(context.Background(), chatID, target, 0, 20)
	if err != nil {
		t.Fatalf("ListForTarget: %v", err)
	}
	slices.Reverse(rows)
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, fmt.Sprintf("%s %s %s %d", r.Action, r.Source, r.ActorKind, r.ActorID))
	}
	return rows, out
}

func manualRecordsCleanup(t *testing.T, chatID int64) {
	t.Helper()
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatModRecord{})
		db.DB.Where("chat_id = ?", chatID).Delete(&models.LogChannel{})
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatManualDefaults{})
	})
}

type manualRecordCase struct {
	name    string
	notice  bool // on newNoticeGoldenSite (the warn family) rather than newModerationGoldenSite
	run     func(t *testing.T, s *botSite)
	target  int64
	want    []string
	until   time.Duration // the last row ends this long from now; 0 for no end date
	reason  string        // the last row's reason
	message int64         // the last row's message ID
	channel bool          // the last row's target is a channel
}

func manualRecordCases() []manualRecordCase {
	const channel int64 = -1001234567890
	user := moderationGoldenTarget.Id
	admin := botSiteAdmin.Id
	row := func(action, source string) []string {
		return []string{fmt.Sprintf("%s %s admin %d", action, source, admin)}
	}
	command := func(call func(*gotgbot.Bot, *ext.Context) error, text string, reply, channelReply bool) func(*testing.T, *botSite) {
		return func(t *testing.T, s *botSite) { _ = call(s.bot, s.commandCtx(text, reply, channelReply)) }
	}
	press := func(call func(*gotgbot.Bot, *ext.Context) error, namespace string, fields map[string]string) func(*testing.T, *botSite) {
		return func(t *testing.T, s *botSite) {
			data := encodeCallbackData(namespace, fields)
			if err := call(s.bot, newModuleCallbackContext(s.bot, s.chat, botSiteAdmin, data)); err != ext.EndGroups {
				t.Fatalf("%s button error = %v, want EndGroups", namespace, err)
			}
		}
	}
	warned := func(then func(*testing.T, *botSite)) func(*testing.T, *botSite) {
		return func(t *testing.T, s *botSite) {
			if err := warnsModule.warnUser(s.bot, s.commandCtx("/warn spam", true, false)); err != ext.EndGroups {
				t.Fatalf("/warn error = %v", err)
			}
			then(t, s)
		}
	}
	withDefault := func(set func(context.Context, int64, int, int64) error, then func(*testing.T, *botSite)) func(*testing.T, *botSite) {
		return func(t *testing.T, s *botSite) {
			if err := set(context.Background(), s.chat.Id, 3600, admin); err != nil {
				t.Fatalf("set the default duration: %v", err)
			}
			then(t, s)
		}
	}
	id := strconv.FormatInt(user, 10)
	warnRow := row("warn", "command")[0]
	limit := func(mode string) func(*testing.T, *botSite) {
		return func(t *testing.T, s *botSite) {
			if err := warns.SetWarnLimit(s.chat.Id, 2); err != nil {
				t.Fatalf("SetWarnLimit: %v", err)
			}
			if err := warns.SetWarnMode(s.chat.Id, mode); err != nil {
				t.Fatalf("SetWarnMode: %v", err)
			}
		}
	}

	return []manualRecordCase{
		{name: "ban", run: command(bansModule.ban, "/ban spam", true, false), target: user, want: row("ban", "command"), reason: "spam"},
		{name: "ban with a default duration", run: withDefault(modtuning.SetDefaultBanSecs,
			command(bansModule.ban, "/ban spam", true, false)), target: user, want: row("ban", "command"), reason: "spam",
			until: time.Hour},
		{name: "mute with a default duration", run: withDefault(modtuning.SetDefaultMuteSecs,
			command(mutesModule.mute, "/mute noise", true, false)), target: user, want: row("mute", "command"), reason: "noise",
			until: time.Hour},
		{name: "ban channel", run: command(bansModule.ban, "/ban -1001234567890", true, true), target: channel,
			want: row("ban", "command"), channel: true},
		{name: "ban channel without reply does nothing", run: command(bansModule.ban, "/ban -1001234567890", false, false), target: channel},
		{name: "dban", run: command(bansModule.dBan, "/dban bad post", true, false), target: user, want: row("ban", "command"),
			reason: "bad post", message: 303},
		{name: "sban", run: command(bansModule.sBan, "/sban", true, false), target: user, want: row("ban", "command")},
		{name: "sban whose delete failed", run: func(t *testing.T, s *botSite) {
			s.client.errors["deleteMessage"] = &gotgbot.TelegramError{Code: 400, Description: "Bad Request: no rights"}
			_ = bansModule.sBan(s.bot, s.commandCtx("/sban", true, false))
		}, target: user, want: row("ban", "command")},
		{name: "tban", run: command(bansModule.tBan, "/tban 2h flood", true, false), target: user, want: row("ban", "command"),
			until: 2 * time.Hour, reason: "flood"},
		{name: "kick", run: command(bansModule.kick, "/kick spam", true, false), target: user, want: row("kick", "command"), reason: "spam"},
		{name: "dkick", run: command(bansModule.dkick, "/dkick", true, false), target: user, want: row("kick", "command"), message: 303},
		{name: "skick", run: command(bansModule.sKick, "/skick", true, false), target: user, want: row("kick", "command")},
		{name: "mute", run: command(mutesModule.mute, "/mute noise", true, false), target: user, want: row("mute", "command"), reason: "noise"},
		{name: "dmute", run: command(mutesModule.dMute, "/dmute", true, false), target: user, want: row("mute", "command"), message: 303},
		{name: "smute", run: command(mutesModule.sMute, "/smute", true, false), target: user, want: row("mute", "command")},
		{name: "tmute", run: command(mutesModule.tMute, "/tmute 30m", true, false), target: user, want: row("mute", "command"),
			until: 30 * time.Minute},
		{name: "unban", run: command(bansModule.unban, "/unban "+id, false, false), target: user, want: row("unban", "command")},
		{name: "unmute", run: command(mutesModule.unmute, "/unmute "+id, false, false), target: user, want: row("unmute", "command")},
		{name: "kickme", run: command(bansModule.kickme, "/kickme", false, false), target: botSiteAdmin.Id},
		{name: "refused ban", run: func(t *testing.T, s *botSite) {
			s.client.errors["banChatMember"] = &gotgbot.TelegramError{Code: 400, Description: "Bad Request: not enough rights"}
			_ = bansModule.ban(s.bot, s.commandCtx("/ban spam", true, false))
		}, target: user},
		{name: "ban whose reply failed", run: func(t *testing.T, s *botSite) {
			s.client.errors["sendMessage"] = &gotgbot.TelegramError{Code: 400, Description: "Bad Request: chat not found"}
			_ = bansModule.ban(s.bot, s.commandCtx("/ban spam", true, false))
		}, target: user, want: row("ban", "command"), reason: "spam"},

		{name: "warn", notice: true, run: command(warnsModule.warnUser, "/warn spam", true, false), target: user,
			want: []string{warnRow}, reason: "spam"},
		{name: "dwarn", notice: true, run: command(warnsModule.dWarnUser, "/dwarn spam", true, false), target: user,
			want: []string{warnRow}, reason: "spam", message: 303},
		{name: "swarn", notice: true, run: command(warnsModule.sWarnUser, "/swarn spam", true, false), target: user,
			want: []string{warnRow}, reason: "spam"},
		{name: "warn at the limit", notice: true, run: func(t *testing.T, s *botSite) {
			limit("ban")(t, s)
			noticeGoldenWarn(t, s, warnsModule.warnUser, "/warn one", "/warn two")
		}, target: user, want: []string{warnRow, warnRow, "ban warnlimit rule 0"}, reason: "two"},
		{name: "automatic warn at the limit", notice: true, run: func(t *testing.T, s *botSite) {
			limit("mute")(t, s)
			for range 2 {
				ctx := noticeGoldenMessage(s, 101, "spam", false)
				if err := warnsModule.warnThisUser(s.bot, ctx, user, "listed word", "warn", warnSourceAuto); err != ext.EndGroups {
					t.Fatalf("warnThisUser error = %v", err)
				}
			}
		}, target: user, want: []string{"warn blacklist rule 0", "warn blacklist rule 0", "mute warnlimit rule 0"},
			reason: "listed word"},
		{name: "rmwarn", notice: true, run: warned(command(warnsModule.removeWarn, "/rmwarn", true, false)), target: user,
			want: []string{warnRow, row("unwarn", "command")[0]}},
		{name: "rmwarn with nothing", notice: true, run: command(warnsModule.removeWarn, "/rmwarn", true, false), target: user},
		{name: "remove warn button", notice: true, run: warned(press(warnsModule.rmWarnButton, "rmWarn", map[string]string{"u": id})),
			target: user, want: []string{warnRow, row("unwarn", "command")[0]}},
		{name: "resetwarns", notice: true, run: warned(command(warnsModule.resetWarns, "/resetwarns", true, false)), target: user,
			want: []string{warnRow, row("resetwarns", "command")[0]}},
		{name: "resetwarns with nothing", notice: true, run: command(warnsModule.resetWarns, "/resetwarns", true, false), target: user},

		{name: "report kick", run: press(reportsModule.markResolvedButtonHandler, "report",
			map[string]string{"a": "kick", "u": id, "m": "303"}), target: user, want: row("kick", "report"), message: 303},
		{name: "report ban", run: press(reportsModule.markResolvedButtonHandler, "report",
			map[string]string{"a": "ban", "u": id, "m": "303"}), target: user, want: row("ban", "report"), message: 303},
		{name: "report delete", run: press(reportsModule.markResolvedButtonHandler, "report",
			map[string]string{"a": "delete", "u": id, "m": "303"}), target: user, want: row("delete", "report"), message: 303},
		{name: "report delete of a message already gone", run: func(t *testing.T, s *botSite) {
			s.client.errors["deleteMessage"] = &gotgbot.TelegramError{Code: 400, Description: "Bad Request: message to delete not found"}
			press(reportsModule.markResolvedButtonHandler, "report", map[string]string{"a": "delete", "u": id, "m": "303"})(t, s)
		}, target: user},
		{name: "unmute button", run: press(bansModule.unrestrictButtonHandler, "unrestrict",
			map[string]string{"a": "unmute", "u": id}), target: user, want: row("unmute", "command")},
		{name: "unban button", run: press(bansModule.unrestrictButtonHandler, "unrestrict",
			map[string]string{"a": "unban", "u": id}), target: user, want: row("unban", "command")},
		{name: "restrict kick button", run: press(bansModule.restrictButtonHandler, "restrict",
			map[string]string{"a": "kick", "u": id}), target: user, want: row("kick", "command")},
		{name: "restrict mute button", run: press(bansModule.restrictButtonHandler, "restrict",
			map[string]string{"a": "mute", "u": id}), target: user, want: row("mute", "command")},
		{name: "restrict ban button", run: press(bansModule.restrictButtonHandler, "restrict",
			map[string]string{"a": "ban", "u": id}), target: user, want: row("ban", "command")},
		{name: "join request ban", run: press(greetingsModule.joinRequestHandler, "join_request",
			map[string]string{"a": "ban", "u": id}), target: user, want: row("ban", "command")},
		{name: "refused join request ban", run: func(t *testing.T, s *botSite) {
			s.client.errors["banChatMember"] = &gotgbot.TelegramError{Code: 400, Description: "Bad Request: not enough rights"}
			_ = greetingsModule.joinRequestHandler(s.bot, newModuleCallbackContext(s.bot, s.chat, botSiteAdmin,
				encodeCallbackData("join_request", map[string]string{"a": "ban", "u": id})))
		}, target: user},
	}
}

func TestManualActionsAreRecorded(t *testing.T) {
	withModerationGoldenLocales(t)
	for _, tc := range manualRecordCases() {
		t.Run(tc.name, func(t *testing.T) {
			var s *botSite
			if tc.notice {
				s = newNoticeGoldenSite(t, "bot:punish_manual")
			} else {
				s = newModerationGoldenSite(t)
			}
			manualRecordsCleanup(t, s.chat.Id)
			start := time.Now()
			tc.run(t, s)

			rows, got := manualRows(t, s.chat.Id, tc.target)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("rows = %q, want %q", got, tc.want)
			}
			if len(rows) == 0 {
				return
			}
			last := rows[len(rows)-1]
			if last.Reason != tc.reason || last.MessageID != tc.message || last.TargetIsChat != tc.channel {
				t.Errorf("row reason %q message %d channel %t, want %q %d %t",
					last.Reason, last.MessageID, last.TargetIsChat, tc.reason, tc.message, tc.channel)
			}
			switch {
			case tc.until == 0:
				if last.UntilAt != nil {
					t.Errorf("row ends at %v, want no end date", last.UntilAt)
				}
			case last.UntilAt == nil || last.UntilAt.Sub(start.Add(tc.until)).Abs() > time.Minute:
				t.Errorf("row ends at %v, want %v from now", last.UntilAt, tc.until)
			}
		})
	}

	// An anonymous admin's account is in neither the row nor the post.
	t.Run("anonymous admin", func(t *testing.T) {
		s := newNoticeGoldenSite(t, "bot:punish_manual")
		manualRecordsCleanup(t, s.chat.Id)
		channel := uniqueModuleChatID()
		if err := logchannels.Set(s.chat.Id, s.chat.Title, channel); err != nil {
			t.Fatalf("logchannels.Set: %v", err)
		}
		ctx := s.commandCtx("/warn spam", true, false)
		markAnonymousActor(ctx)
		if err := warnsModule.warnUser(s.bot, ctx); err != ext.EndGroups {
			t.Fatalf("/warn error = %v", err)
		}
		if _, got := manualRows(t, s.chat.Id, botSiteTarget.Id); !slices.Equal(got, []string{"warn command anon_admin 0"}) {
			t.Fatalf("rows = %q", got)
		}
		var posts []string
		for _, c := range s.client.callsFor("sendMessage") {
			if fmt.Sprint(c.Params["chat_id"]) == strconv.FormatInt(channel, 10) {
				posts = append(posts, fmt.Sprint(c.Params["text"]))
			}
		}
		if len(posts) != 1 || !strings.Contains(posts[0], "#WARN") || strings.Contains(posts[0], botSiteAdmin.FirstName) ||
			strings.Contains(posts[0], strconv.FormatInt(botSiteAdmin.Id, 10)) {
			t.Fatalf("log posts = %q, want one #WARN post without the admin's name or account", posts)
		}

		// The pipeline commands take the same mark from the update.
		ctx = s.commandCtx("/kick spam", true, false)
		markAnonymousActor(ctx)
		if err := bansModule.kick(s.bot, ctx); err != ext.EndGroups {
			t.Fatalf("/kick error = %v", err)
		}
		want := []string{"warn command anon_admin 0", "kick command anon_admin 0"}
		if _, got := manualRows(t, s.chat.Id, botSiteTarget.Id); !slices.Equal(got, want) {
			t.Fatalf("rows = %q, want %q", got, want)
		}
	})
}
