//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/antiflood"
	"github.com/uasneppy/Xenobot-72/xenobot/db/blacklists"
	dbcache "github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/captcha"
	"github.com/uasneppy/Xenobot-72/xenobot/db/escalation"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/memberreq"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/warns"
)

// autoRows fails unless the chat's rows about target read want, oldest first, and returns them.
func autoRows(t *testing.T, chatID, target int64, want ...string) []modrecords.Record {
	t.Helper()
	rows, got := manualRows(t, chatID, target)
	if !slices.Equal(got, want) {
		t.Fatalf("rows = %q, want %q", got, want)
	}
	return rows
}

// autoLog links a log channel to the site's group and returns what was posted to it.
func autoLog(t *testing.T, s *botSite) func() []string {
	t.Helper()
	channel := uniqueModuleChatID()
	if err := logchannels.Set(s.chat.Id, s.chat.Title, channel); err != nil {
		t.Fatalf("logchannels.Set: %v", err)
	}
	return func() []string {
		var posts []string
		for _, c := range s.client.callsFor("sendMessage") {
			if fmt.Sprint(c.Params["chat_id"]) == strconv.FormatInt(channel, 10) {
				posts = append(posts, fmt.Sprint(c.Params["text"]))
			}
		}
		return posts
	}
}

// autoEndsIn fails unless the row ends about d from now.
func autoEndsIn(t *testing.T, row modrecords.Record, d time.Duration) {
	t.Helper()
	if row.UntilAt == nil || time.Until(*row.UntilAt).Round(time.Minute) != d {
		t.Fatalf("row ends at %v, want %v from now", row.UntilAt, d)
	}
}

// autoBefore fails unless the first call of first comes before the first call of then.
func autoBefore(t *testing.T, s *botSite, first, then string) {
	t.Helper()
	methods := eventMsgMethods(s.client)
	if a, b := eventMsgIndex(methods, first), eventMsgIndex(methods, then); a < 0 || b < 0 || a > b {
		t.Fatalf("calls = %v, want %s before %s", methods, first, then)
	}
}

func autoRefused() error {
	return &gotgbot.TelegramError{Code: 400, Description: "Bad Request: not enough rights"}
}

func TestAutomaticActionsAreRecorded(t *testing.T) {
	defer raidPosts.wait()
	withModerationGoldenLocales(t)
	user := noticeGoldenTarget.Id
	site := func(t *testing.T) *botSite {
		s := newNoticeGoldenSite(t, "bot:punish_auto")
		manualRecordsCleanup(t, s.chat.Id)
		return s
	}

	t.Run("flood", func(t *testing.T) {
		defer raidPosts.wait()
		s := site(t)
		posts := autoLog(t, s)
		noticeGoldenFlood(t, s, "mute", false)
		autoRows(t, s.chat.Id, user, "mute flood rule 0")
		autoBefore(t, s, "restrictChatMember", "sendMessage")
		if got := posts(); len(got) != 1 || !strings.Contains(got[0], "#MUTE\n") || !strings.HasSuffix(got[0], "#AUTO") {
			t.Fatalf("log posts = %q", got)
		}
	})
	t.Run("flood ban of a channel", func(t *testing.T) {
		defer raidPosts.wait()
		s := site(t)
		noticeGoldenFlood(t, s, "ban", true)
		if rows := autoRows(t, s.chat.Id, noticeGoldenChannel.Id, "ban flood rule 0"); !rows[0].TargetIsChat {
			t.Fatal("the channel's row does not say its target is a chat")
		}
	})
	t.Run("flood timed ban", func(t *testing.T) {
		defer raidPosts.wait()
		s := site(t)
		if err := autoFlood(t, s, "tban", 3600); err != ext.ContinueGroups {
			t.Fatalf("checkFlood error = %v", err)
		}
		autoEndsIn(t, autoRows(t, s.chat.Id, user, "ban flood rule 0")[0], time.Hour)
	})
	t.Run("flood inert", func(t *testing.T) {
		defer raidPosts.wait()
		s := site(t)
		noticeGoldenFlood(t, s, "warn", false)
		autoRows(t, s.chat.Id, user)
	})
	t.Run("flood refused", func(t *testing.T) {
		defer raidPosts.wait()
		s := site(t)
		posts := autoLog(t, s)
		s.client.errors["restrictChatMember"] = autoRefused()
		if err := autoFlood(t, s, "mute", 0); err == nil {
			t.Fatal("checkFlood reported no error for the refused mute")
		}
		autoRows(t, s.chat.Id, user)
		if got := posts(); len(got) != 0 {
			t.Fatalf("log posts = %q, want none", got)
		}
	})

	for _, tc := range []struct {
		name, action string
		fail         string // the refused method
		want         []string
	}{
		{name: "mute", action: "mute", want: []string{"mute blacklist rule 0"}},
		{name: "kick", action: "kick", want: []string{"kick blacklist rule 0"}},
		{name: "delete only", action: "none", want: []string{"delete blacklist rule 0"}},
		{name: "delete refused", action: "none", fail: "deleteMessage"},
		{name: "ban refused", action: "ban", fail: "banChatMember", want: []string{"delete blacklist rule 0"}},
		{name: "warn", action: "warn", want: []string{"warn blacklist rule 0"}},
	} {
		t.Run("blacklist "+tc.name, func(t *testing.T) {
			defer raidPosts.wait()
			s := site(t)
			want := ext.ContinueGroups
			if tc.action == "warn" {
				want = ext.EndGroups
			}
			if tc.fail != "" {
				refusal := autoRefused()
				s.client.errors[tc.fail] = refusal
				if tc.fail == "banChatMember" {
					want = refusal // the watcher reports a refused punishment
				}
			}
			noticeGoldenBlacklist(t, s, tc.action, false, want)
			rows := autoRows(t, s.chat.Id, user, tc.want...)
			// The word is one from before whole words, so its record names it with its stars.
			if len(rows) != 0 && (rows[0].MessageID != 101 || rows[0].Reason != "Blacklisted word: '*spam*'") {
				t.Fatalf("row message %d reason %q", rows[0].MessageID, rows[0].Reason)
			}
		})
	}

	// A deleted message with no punishment and no stored warn is a delete row.
	for _, tc := range []struct {
		name, action string
		secs         int
		channel      bool
		setup        func(*testing.T, *botSite)
		want         []string
	}{
		{name: "no restrict right", action: "mute", setup: autoNoRestrict, want: []string{"delete blacklist rule 0"}},
		{name: "mute of a channel", action: "mute", channel: true, want: []string{"delete blacklist rule 0"}},
		{name: "timed mute of a channel", action: "tmute", secs: 3600, channel: true, want: []string{"delete blacklist rule 0"}},
		{name: "end date refused", action: "tmute", secs: 60, setup: autoEndRefused, want: []string{"delete blacklist rule 0"}},
		{name: "warn of a channel", action: "warn", channel: true, want: []string{"delete blacklist rule 0"}},
		{name: "warn never stored", action: "warn", setup: autoMemberUnreadable, want: []string{"delete blacklist rule 0"}},
		{name: "only the notice failed", action: "mute", setup: func(_ *testing.T, s *botSite) {
			s.client.errors["sendMessage"] = autoRefused()
		}, want: []string{"mute blacklist rule 0"}},
	} {
		t.Run("blacklist "+tc.name, func(t *testing.T) {
			defer raidPosts.wait()
			s := site(t)
			if tc.setup != nil {
				tc.setup(t, s)
			}
			t.Cleanup(func() {
				if err := blacklists.RemoveAllBlacklist(s.chat.Id); err != nil {
					t.Errorf("RemoveAllBlacklist: %v", err)
				}
			})
			if err := blacklists.AddBlacklist(s.chat.Id, "spam"); err != nil {
				t.Fatalf("AddBlacklist: %v", err)
			}
			if _, err := blacklists.SetBlacklistActionTimedContext(context.Background(), s.chat.Id, tc.action, tc.secs); err != nil {
				t.Fatalf("SetBlacklistActionTimedContext: %v", err)
			}
			// The watcher's answer differs by path; the record is what is checked.
			_ = blacklistsModule.blacklistWatcher(s.bot, noticeGoldenMessage(s, 101, "this has spam inside", tc.channel))
			target := user
			if tc.channel {
				target = noticeGoldenChannel.Id
			}
			autoRows(t, s.chat.Id, target, tc.want...)
		})
	}

	// A hit that warns and reaches the limit is two decisions, not three.
	t.Run("blacklist warn at the limit", func(t *testing.T) {
		defer raidPosts.wait()
		s := site(t)
		if err := warns.SetWarnLimit(s.chat.Id, 1); err != nil {
			t.Fatalf("SetWarnLimit: %v", err)
		}
		if err := warns.SetWarnMode(s.chat.Id, "ban"); err != nil {
			t.Fatalf("SetWarnMode: %v", err)
		}
		noticeGoldenBlacklist(t, s, "warn", false, ext.EndGroups)
		for _, row := range autoRows(t, s.chat.Id, user, "warn blacklist rule 0", "ban warnlimit rule 0") {
			if row.Reason != "Blacklisted word: '*spam*'" {
				t.Errorf("%s row reason %q, want the word as the list shows it", row.Source, row.Reason)
			}
		}
		autoBefore(t, s, "banChatMember", "sendMessage")
	})

	t.Run("forward blocklist", func(t *testing.T) {
		defer raidPosts.wait()
		env := newFwdWatchEnv(t, "mute")
		manualRecordsCleanup(t, env.group)
		album := func(action string) gotgbot.User {
			env.setAction(action)
			member := env.member()
			for range 3 {
				update := env.forwardUpdate(env.groupChat, &member, channelOrigin(env.source))
				update.Message.MediaGroupId = "album-" + strconv.FormatInt(member.Id, 10)
				env.process(update)
			}
			return member
		}
		muted := album("mute")
		if rows := autoRows(t, env.group, muted.Id, "mute fwdblock rule 0"); rows[0].MessageID == 0 {
			t.Fatal("the row names no message")
		}
		autoRows(t, env.group, album("none").Id, "delete fwdblock rule 0")
		autoRows(t, env.group, album("warn").Id, "warn fwdblock rule 0")

		// Warn rows and punishment and delete rows carry the same reason.
		warned, _ := manualRows(t, env.group, album("warn").Id)
		for _, action := range []string{"mute", "none"} {
			rows, _ := manualRows(t, env.group, album(action).Id)
			if len(rows) != 1 || rows[0].Reason == "" || rows[0].Reason != warned[0].Reason {
				t.Fatalf("%s rows = %+v, want the reason %q", action, rows, warned[0].Reason)
			}
		}

		// A message that was already gone is not recorded; its notice is posted as before.
		env.setAction("none")
		env.fake.script("deleteMessage", env.group,
			staffFakeError(400, "Bad Request: message to delete not found"))
		gone := env.member()
		sent := len(env.fake.sentTo(env.group))
		env.forward(gone)
		autoRows(t, env.group, gone.Id)
		if len(env.fake.sentTo(env.group)) != sent+1 {
			t.Fatal("the deletion notice of a message already gone was not posted as before")
		}
	})

	for _, tc := range []struct {
		name, action string
		setup        func(*testing.T, *fwdWatchEnv, gotgbot.User)
	}{
		{name: "no restrict right", action: "mute", setup: func(t *testing.T, env *fwdWatchEnv, _ gotgbot.User) {
			env.bot.BotClient = autoNoRestrictClient{env.bot.BotClient}
		}},
		{name: "punishment refused", action: "ban", setup: func(_ *testing.T, env *fwdWatchEnv, _ gotgbot.User) {
			env.fake.script("banChatMember", env.group, autoRefused())
		}},
		{name: "end date refused", action: "mute", setup: func(t *testing.T, env *fwdWatchEnv, _ gotgbot.User) {
			escalationLadder(t, env.group, escalation.Step{Action: "tmute", Secs: 60})
			autoEndRefused(t, nil)
		}},
		{name: "warn never stored", action: "warn", setup: func(_ *testing.T, env *fwdWatchEnv, member gotgbot.User) {
			env.bot.BotClient = autoUnreadableClient{env.bot.BotClient, member.Id}
		}},
	} {
		t.Run("forward blocklist "+tc.name, func(t *testing.T) {
			defer raidPosts.wait()
			env := newFwdWatchEnv(t, tc.action)
			manualRecordsCleanup(t, env.group)
			member := env.member()
			tc.setup(t, env, member)
			for range 3 {
				update := env.forwardUpdate(env.groupChat, &member, channelOrigin(env.source))
				update.Message.MediaGroupId = "album-" + strconv.FormatInt(member.Id, 10)
				env.process(update)
			}
			autoRows(t, env.group, member.Id, "delete fwdblock rule 0")
		})
	}

	t.Run("requirement", func(t *testing.T) {
		defer raidPosts.wait()
		env := newScreenGoldenMreqEnv(t)
		manualRecordsCleanup(t, env.chat.Id)
		if err := warns.SetWarnLimit(env.chat.Id, 1); err != nil {
			t.Fatalf("SetWarnLimit: %v", err)
		}
		if err := warns.SetWarnMode(env.chat.Id, "ban"); err != nil {
			t.Fatalf("SetWarnMode: %v", err)
		}
		enforce := func(action int) gotgbot.User {
			env.mreqRules(map[memberreq.Rule]int{memberreq.RuleLastName: action})
			member := screenGoldenReqMember(env)
			env.mreqEnforce(env.mreqCase(member))
			return member
		}
		rows := autoRows(t, env.chat.Id, enforce(models.RequirementActionMute).Id, "mute requirement rule 0")
		if rows[0].UntilAt != nil || rows[0].Reason == "" {
			t.Fatalf("row ends at %v with reason %q, want no end date and a reason", rows[0].UntilAt, rows[0].Reason)
		}
		autoRows(t, env.chat.Id, enforce(models.RequirementActionWarn).Id,
			"warn requirement rule 0", "ban warnlimit rule 0")
		env.fake.script("unbanChatMember", env.chat.Id, autoRefused())
		autoRows(t, env.chat.Id, enforce(models.RequirementActionKick).Id)
	})

	for _, action := range []string{"kick", "ban", "mute"} {
		t.Run("captcha "+action, func(t *testing.T) {
			defer raidPosts.wait()
			s := newScreenGoldenSite(t)
			manualRecordsCleanup(t, s.chat.Id)
			screenGoldenCaptcha(t, s, action, false)
			rows := autoRows(t, s.chat.Id, user, action+" captcha rule 0")
			if action == "mute" {
				autoEndsIn(t, rows[0], captchaFailureMuteSpan)
			} else if rows[0].UntilAt != nil {
				t.Fatalf("row ends at %v", rows[0].UntilAt)
			}
		})
	}

	t.Run("captcha refused", func(t *testing.T) {
		defer raidPosts.wait()
		s := newScreenGoldenSite(t)
		manualRecordsCleanup(t, s.chat.Id)
		s.client.errors["banChatMember"] = autoRefused()
		attempt, err := captcha.CreateCaptchaAttemptPreMessage(user, s.chat.Id, "7", 2)
		if err != nil {
			t.Fatalf("CreateCaptchaAttemptPreMessage: %v", err)
		}
		if _, applied := handleCaptchaTimeout(s.bot, s.chat.Id, user, attempt.ID, screenGoldenChallenge, "ban"); applied {
			t.Fatal("the refused ban reads as applied")
		}
		autoRows(t, s.chat.Id, user)
	})

	for _, refused := range []bool{false, true} {
		t.Run(fmt.Sprintf("AI spam, delete refused %t", refused), func(t *testing.T) {
			defer raidPosts.wait()
			e := newAISpamNoticeEnv(t)
			manualRecordsCleanup(t, e.chat.Id)
			posts := autoLog(t, e.botSite)
			if refused {
				e.client.errors["deleteMessage"] = &gotgbot.TelegramError{Code: 400, Description: "Bad Request: message can't be deleted"}
			}
			id := e.spam(t, noticeGoldenTarget, 0)
			if refused {
				autoRows(t, e.chat.Id, user)
				return
			}
			rows := autoRows(t, e.chat.Id, user, "delete aispam ai 0")
			if rows[0].Reason != "" || rows[0].MessageID != id {
				t.Fatalf("row reason %q message %d, want none and %d", rows[0].Reason, rows[0].MessageID, id)
			}
			got := posts()
			if len(got) != 1 {
				t.Fatalf("log posts = %q, want one", got)
			}
			// The deleted text is in the code block, and only there may its words appear: the lines
			// around it carry neither the verdict's category nor its probability.
			head, block, ok := strings.Cut(got[0], "\n<code>")
			if !ok || block != aispamNoticeSpamText+"</code>\n#id42 #AUTO" || !strings.Contains(head, "#DELETE\n") ||
				strings.Contains(head, "scam") || strings.Contains(head, "0.95") {
				t.Fatalf("log post = %q, want the text and no verdict", got[0])
			}
		})
	}

	t.Run("staff action and undo", func(t *testing.T) {
		defer raidPosts.wait()
		env := newStaffActionEnv(t, 2)
		done, refused := env.groups[0], env.groups[1]
		manualRecordsCleanup(t, done)
		manualRecordsCleanup(t, refused)
		env.fake.script("banChatMember", refused, autoRefused())
		presser := env.undoPresser("Bob")

		_, msgID := env.startRun("/ban 4242 spamming")
		env.waitRuns()
		action, _ := recordOfCard(t, msgID)
		banned := fmt.Sprintf("ban staff staff %d", env.issuer.Id)
		if rows := autoRows(t, done, staffTestTarget, banned); rows[0].Reason != "spamming" || rows[0].UntilAt != nil {
			t.Fatalf("row reason %q until %v", rows[0].Reason, rows[0].UntilAt)
		}
		autoRows(t, refused, staffTestTarget)

		env.runUndo(presser, msgID, action.ID)
		undone := autoRows(t, done, staffTestTarget, banned, fmt.Sprintf("unban staff staff %d", presser.Id))
		if undone[1].Reason != "" {
			t.Fatalf("undo row reason = %q, want none", undone[1].Reason)
		}
		autoRows(t, refused, staffTestTarget)
		autoRows(t, env.staffChat, staffTestTarget)

		// Undoing an unban puts the ban back.
		env.fake.setMember(done, staffTestTarget, staffFakeMember{Status: gotgbot.ChatMemberStatusKicked})
		_, msgID = env.startRun("/unban 4242")
		env.waitRuns()
		action, _ = recordOfCard(t, msgID)
		env.runUndo(presser, msgID, action.ID)
		autoRows(t, done, staffTestTarget, banned, fmt.Sprintf("unban staff staff %d", presser.Id),
			fmt.Sprintf("unban staff staff %d", env.issuer.Id), fmt.Sprintf("ban staff staff %d", presser.Id))
	})

	until := time.Now().Add(2 * time.Hour).Truncate(time.Second)
	for _, tc := range []struct {
		name, command string
		before        staffFakeMember
		want          []string
	}{
		{name: "ban", command: "/unban 4242", want: []string{"unban", "ban"},
			before: staffFakeMember{Status: gotgbot.ChatMemberStatusKicked, UntilDate: until.Unix()}},
		{name: "mute", command: "/unmute 4242", want: []string{"unmute", "mute"},
			before: staffFakeMember{Status: gotgbot.ChatMemberStatusRestricted, IsMember: true, UntilDate: until.Unix(),
				Perms: &gotgbot.ChatPermissions{}}},
	} {
		t.Run("undo restores a timed "+tc.name, func(t *testing.T) {
			defer raidPosts.wait()
			env := newStaffActionEnv(t, 1)
			group := env.groups[0]
			manualRecordsCleanup(t, group)
			presser := env.undoPresser("Bob")
			env.fake.setMember(group, staffTestTarget, tc.before)
			_, msgID := env.startRun(tc.command)
			env.waitRuns()
			action, _ := recordOfCard(t, msgID)
			env.runUndo(presser, msgID, action.ID)
			rows := autoRows(t, group, staffTestTarget,
				fmt.Sprintf("%s staff staff %d", tc.want[0], env.issuer.Id),
				fmt.Sprintf("%s staff staff %d", tc.want[1], presser.Id))
			if rows[1].UntilAt == nil || !rows[1].UntilAt.Equal(until) {
				t.Fatalf("restored row ends at %v, want %v", rows[1].UntilAt, until)
			}
		})
	}

	t.Run("requirement mute lifted as undeliverable", func(t *testing.T) {
		defer raidPosts.wait()
		env, member, _ := mreqUndeliverable(t)
		manualRecordsCleanup(t, env.chat.Id)
		env.mreqEnforce(env.mreqCase(member))
		if n := len(env.calls("restrictChatMember")); n != 2 {
			t.Fatalf("restrictChatMember calls = %d, want the mute and its lift", n)
		}
		autoRows(t, env.chat.Id, member.Id)
	})

	t.Run("lockdown ban is not recorded", func(t *testing.T) {
		defer raidPosts.wait()
		env := newLockdownEnv(t)
		manualRecordsCleanup(t, env.chat.Id)
		env.lockAsAdmin("raid")
		raider := env.newJoiner("Raider")
		env.join(raider, raider, "https://t.me/+abc")
		env.cycle()
		if len(env.bansOf(raider.Id)) != 1 {
			t.Fatal("the lockdown did not ban the joiner")
		}
		autoRows(t, env.chat.Id, raider.Id)
	})
}

// autoFlood floods with a limit of 1 and the given action, and returns checkFlood's answer to the
// flooding message.
func autoFlood(t *testing.T, s *botSite, action string, secs int) error {
	t.Helper()
	resetAntifloodState(t)
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", s.chat.Id).Delete(&models.AntifloodSettings{})
		dbcache.DeleteCache(dbcache.CacheKey("antiflood", s.chat.Id))
		resetAntifloodState(t)
	})
	if err := antiflood.SetFlood(s.chat.Id, 1); err != nil {
		t.Fatalf("SetFlood: %v", err)
	}
	if err := antiflood.SetFloodActionContext(context.Background(), s.chat.Id, action, secs); err != nil {
		t.Fatalf("SetFloodActionContext: %v", err)
	}
	_ = antifloodModule.checkFlood(s.bot, noticeGoldenMessage(s, 101, "flood", false))
	return antifloodModule.checkFlood(s.bot, noticeGoldenMessage(s, 102, "flood", false))
}

// autoNoRestrictClient answers every member lookup about the bot without its restrict right.
type autoNoRestrictClient struct{ gotgbot.BotClient }

func (c autoNoRestrictClient) RequestWithContext(
	ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts,
) (json.RawMessage, error) {
	raw, err := c.BotClient.RequestWithContext(ctx, token, method, params, opts)
	if method == "getChatMember" || method == "getChatAdministrators" {
		raw = json.RawMessage(strings.ReplaceAll(string(raw), `"can_restrict_members":true`, `"can_restrict_members":false`))
	}
	return raw, err
}

func autoNoRestrict(_ *testing.T, s *botSite) {
	s.bot.BotClient = autoNoRestrictClient{s.bot.BotClient}
}

// autoUnreadableClient fails every member lookup about one user, so no warn of them is stored.
type autoUnreadableClient struct {
	gotgbot.BotClient
	user int64
}

func (c autoUnreadableClient) RequestWithContext(
	ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts,
) (json.RawMessage, error) {
	if method == "getChatMember" && fmt.Sprint(params["user_id"]) == strconv.FormatInt(c.user, 10) {
		return nil, autoRefused()
	}
	return c.BotClient.RequestWithContext(ctx, token, method, params, opts)
}

func autoMemberUnreadable(_ *testing.T, s *botSite) {
	s.bot.BotClient = autoUnreadableClient{s.bot.BotClient, noticeGoldenTarget.Id}
}

// autoEndRefused moves the punishment clock an hour on at every reading, so a short timed
// punishment's end date is already too close when it is checked and nothing is sent.
func autoEndRefused(t *testing.T, _ *botSite) {
	t.Helper()
	at := time.Now()
	mreqSwap(t, &punishNow, func() time.Time {
		at = at.Add(time.Hour)
		return at
	})
}
