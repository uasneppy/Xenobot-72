package modules

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// modLogSite is a bot site in an English supergroup with a log channel.
type modLogSite struct {
	*botSite
	channel int64
	mr      *miniredis.Miniredis
	now     time.Time
}

func newModLogSite(t *testing.T) *modLogSite {
	t.Helper()
	withRealLocales(t)
	s := &modLogSite{botSite: newBotSite(t, "supergroup"), channel: uniqueModuleChatID()}
	s.addChat(&s.chat)
	mr, client := withChatRedis(t)
	s.mr, s.now = mr, time.Date(2026, 12, 21, 12, 0, 30, 0, time.UTC)
	mreqSwap(t, &modLogNow, func() time.Time { return s.now })
	mreqSwap(t, &modLogRedis, func() *redis.Client { return client })
	return s
}

// addChat makes chat an English group linked to the site's log channel.
func (s *modLogSite) addChat(chat *gotgbot.Chat) {
	t := s.t
	t.Helper()
	if err := lang.ChangeGroupLanguage(chat.Id, "en"); err != nil {
		t.Fatalf("ChangeGroupLanguage: %v", err)
	}
	if err := logchannels.Set(chat.Id, chat.Title, s.channel); err != nil {
		t.Fatalf("logchannels.Set: %v", err)
	}
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chat.Id).Delete(&models.ChatModRecord{})
		db.DB.Where("chat_id = ?", chat.Id).Delete(&models.LogChannel{})
		db.DB.Where("chat_id = ?", chat.Id).Delete(&models.Chat{})
	})
}

// posts returns the texts sent to the log channel.
func (s *modLogSite) posts() []string {
	var out []string
	for _, c := range s.client.callsFor("sendMessage") {
		if fmt.Sprint(c.Params["chat_id"]) == strconv.FormatInt(s.channel, 10) {
			out = append(out, fmt.Sprint(c.Params["text"]))
		}
	}
	return out
}

func (s *modLogSite) records(target int64) []modrecords.Record {
	s.t.Helper()
	rows, err := modrecords.ListForTarget(context.Background(), s.chat.Id, target, 0, 100)
	if err != nil {
		s.t.Fatalf("ListForTarget: %v", err)
	}
	return rows
}

func (s *modLogSite) header() string {
	return fmt.Sprintf("<b>Bot Site Chat</b> (<code>%d</code>)\n", s.chat.Id)
}

func (s *modLogSite) rule(target int64, action string) modEntry {
	return modEntry{
		Chat: &s.chat, TargetID: target, ActorKind: modrecords.ActorRule,
		Action: action, Source: modrecords.SourceFlood,
	}
}

// deadlineBotClient notes the deadline of every send.
type deadlineBotClient struct {
	*moduleBotClient
	deadlines []time.Time
}

func (c *deadlineBotClient) RequestWithContext(ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts) (json.RawMessage, error) {
	if method == "sendMessage" {
		deadline, _ := ctx.Deadline()
		c.deadlines = append(c.deadlines, deadline)
	}
	return c.moduleBotClient.RequestWithContext(ctx, token, method, params, opts)
}

func TestRecordModeration(t *testing.T) {
	t.Run("an admin action is stored and posted", func(t *testing.T) {
		s := newModLogSite(t)
		target, admin := uniqueLinkOwnerID(), uniqueLinkOwnerID()
		until := time.Date(2026, 12, 22, 9, 30, 0, 0, time.UTC).Unix()
		id := recordModeration(s.bot, modEntry{
			Chat: &s.chat, TargetID: target, TargetName: "A<b>&", Actor: &gotgbot.User{Id: admin, FirstName: "Bo\u202e<ss>"},
			ActorKind: modrecords.ActorAdmin, Action: modrecords.ActionMute, Source: modrecords.SourceCommand,
			Reason: "x<b>& {id}", Until: until, MessageID: 77,
		})
		rows := s.records(target)
		if id == 0 || len(rows) != 1 {
			t.Fatalf("id = %d, rows = %+v", id, rows)
		}
		r := rows[0]
		if r.ID != id || r.ActorID != admin || r.ActorKind != modrecords.ActorAdmin || r.Action != "mute" ||
			r.Source != "command" || r.Reason != "x<b>& {id}" || r.MessageID != 77 || r.TargetIsChat ||
			r.UntilAt == nil || r.UntilAt.Unix() != until {
			t.Fatalf("row = %+v", r)
		}
		want := s.header() + fmt.Sprintf("#MUTE\nUser: <a href=\"tg://user?id=%d\">A&lt;b&gt;&amp;</a> (<code>%d</code>)\n"+
			"Admin: <a href=\"tg://user?id=%d\">Bo&lt;ss&gt;</a>\n"+
			"Reason: x&lt;b&gt;&amp; {id}\nUntil: %s\nRecord: #%d",
			target, target, admin, formatChatTime(time.Unix(until, 0), chatClockOf(s.chat.Id), "02.01.2006 15:04"), id)
		if got := s.posts(); len(got) != 1 || got[0] != want {
			t.Fatalf("posts = %q\nwant %q", got, want)
		}
		sent := s.client.callsFor("sendMessage")[0].Params
		if !strings.Contains(fmt.Sprintf("%+v", sent["link_preview_options"]), "true") || sent["parse_mode"] != "HTML" {
			t.Fatalf("send params = %+v", sent)
		}
	})

	t.Run("an automatic action names the rule and uses its own category", func(t *testing.T) {
		s := newModLogSite(t)
		if err := logchannels.SetCategory(s.chat.Id, logchannels.CategoryAdmin, false); err != nil {
			t.Fatal(err)
		}
		channel := uniqueModuleChatID()
		id := recordModeration(s.bot, modEntry{
			Chat: &s.chat, TargetID: channel, TargetIsChat: true, TargetName: "<News>",
			ActorKind: modrecords.ActorRule, Action: modrecords.ActionBan, Source: modrecords.SourceBlacklist,
		})
		want := s.header() + fmt.Sprintf("#AUTO_BAN\nUser: &lt;News&gt; (<code>%d</code>)\nRule: blocklist\nRecord: #%d", channel, id)
		if got := s.posts(); len(got) != 1 || got[0] != want {
			t.Fatalf("posts = %q\nwant %q", got, want)
		}
		rows := s.records(channel)
		if len(rows) != 1 || !rows[0].TargetIsChat || rows[0].ActorID != 0 || rows[0].UntilAt != nil {
			t.Fatalf("rows = %+v", rows)
		}
	})

	t.Run("a category that is off and no log channel store without posting", func(t *testing.T) {
		s := newModLogSite(t)
		target := uniqueLinkOwnerID()
		if err := logchannels.SetCategory(s.chat.Id, logchannels.CategoryAutomated, false); err != nil {
			t.Fatal(err)
		}
		if recordModeration(s.bot, s.rule(target, modrecords.ActionMute)) == 0 {
			t.Fatal("not stored")
		}
		if err := logchannels.Unset(s.chat.Id); err != nil {
			t.Fatal(err)
		}
		if recordModeration(s.bot, s.rule(target, modrecords.ActionKick)) == 0 {
			t.Fatal("not stored")
		}
		if got := s.client.callsFor("sendMessage"); len(got) != 0 || len(s.records(target)) != 2 {
			t.Fatalf("sends = %+v, rows = %d", got, len(s.records(target)))
		}
	})

	t.Run("SkipLog stores only", func(t *testing.T) {
		s := newModLogSite(t)
		target := uniqueLinkOwnerID()
		e := s.rule(target, modrecords.ActionMute)
		e.SkipLog = true
		if recordModeration(s.bot, e) == 0 || len(s.posts()) != 0 || len(s.records(target)) != 1 {
			t.Fatalf("posts = %q, rows = %d", s.posts(), len(s.records(target)))
		}
	})

	t.Run("a failed store still posts and logs one line of IDs", func(t *testing.T) {
		s := newModLogSite(t)
		target, admin := uniqueLinkOwnerID(), uniqueLinkOwnerID()
		mreqSwap(t, &modRecordAdd, func(ctx context.Context, _ modrecords.Record) (int64, error) {
			if d, ok := ctx.Deadline(); !ok || time.Until(d) > 2*time.Second {
				t.Errorf("write deadline = %v %v, want at most 2 s", d, ok)
			}
			return 0, errors.New("secret-db-text")
		})
		var buf bytes.Buffer
		previous := log.StandardLogger().Out
		log.SetOutput(&buf)
		t.Cleanup(func() { log.SetOutput(previous) })
		id := recordModeration(s.bot, modEntry{
			Chat: &s.chat, TargetID: target, TargetName: "Secretname", Actor: &gotgbot.User{Id: admin},
			ActorKind: modrecords.ActorAdmin, Action: modrecords.ActionWarn, Source: modrecords.SourceCommand,
			Reason: "secretreason",
		})
		log.SetOutput(previous)
		if got := s.posts(); id != 0 || len(got) != 1 || strings.Contains(got[0], "Record:") {
			t.Fatalf("id = %d, posts = %q", id, got)
		}
		out := buf.String()
		if strings.Count(out, `"level":"warning"`) != 1 || !strings.Contains(out, strconv.FormatInt(s.chat.Id, 10)) ||
			!strings.Contains(out, strconv.FormatInt(target, 10)) {
			t.Fatalf("log = %q, want one warning with the IDs", out)
		}
		for _, secret := range []string{"Secretname", "secretreason", "secret-db-text"} {
			if strings.Contains(out, secret) {
				t.Fatalf("log holds %q: %q", secret, out)
			}
		}
	})

	t.Run("an admin post says who acted only as far as it may", func(t *testing.T) {
		s := newModLogSite(t)
		tapper := &gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Tapper"}
		for _, kind := range []string{modrecords.ActorAnonAdmin, modrecords.ActorStaff} {
			e := s.rule(uniqueLinkOwnerID(), modrecords.ActionBan)
			e.ActorKind, e.Source, e.Actor = kind, modrecords.SourceCommand, tapper
			recordModeration(s.bot, e)
		}
		posts := s.posts()
		if len(posts) != 2 || !strings.Contains(posts[0], "\nAdmin: an admin\n") || strings.Contains(posts[1], "Admin:") {
			t.Fatalf("posts = %q", posts)
		}
		for _, post := range posts {
			if strings.Contains(post, "Tapper") || strings.Contains(post, strconv.FormatInt(tapper.Id, 10)) {
				t.Fatalf("post names the tapper: %q", post)
			}
		}
	})

	t.Run("a refused and a failed post each leave one warning", func(t *testing.T) {
		for name, sendErr := range map[string]error{
			"refused": errors.New("Bad Request: need administrator rights in the channel chat"),
			"failed":  errors.New("secret-telegram-text"),
		} {
			s := newModLogSite(t)
			target := uniqueLinkOwnerID()
			s.client.errors["sendMessage"] = sendErr
			var buf bytes.Buffer
			previous := log.StandardLogger().Out
			log.SetOutput(&buf)
			recordModeration(s.bot, s.rule(target, modrecords.ActionMute))
			log.SetOutput(previous)
			out := buf.String()
			if len(s.posts()) != 1 || strings.Count(out, `"level":"warning"`) != 1 ||
				!strings.Contains(out, strconv.FormatInt(s.chat.Id, 10)) ||
				!strings.Contains(out, strconv.FormatInt(target, 10)) || strings.Contains(out, "secret-telegram-text") {
				t.Errorf("%s: posts = %d, log = %q", name, len(s.posts()), out)
			}
		}
	})

	t.Run("every word exists in every language", func(t *testing.T) {
		withRealLocales(t)
		keys := []string{"modlog_user", "modlog_rule", "modlog_reason", "modlog_until", "modlog_record", "modlog_more", "modlog_admin"}
		for _, key := range modLogRuleKeys {
			keys = append(keys, key)
		}
		for _, key := range modLogCountKeys {
			keys = append(keys, key)
		}
		for _, code := range []string{"uk", "en", "es", "fr", "hi", "id", "pt", "ru"} {
			tr := i18n.MustNewTranslator(code)
			for _, key := range keys {
				if text, err := tr.GetString(key); err != nil || text == "" {
					t.Errorf("%s %s = %q, %v", code, key, text, err)
				}
			}
		}
	})
}

func TestModerationLogCap(t *testing.T) {
	// flood records 12 automatic actions in the site's stopped minute: ten mutes and two deletions.
	flood := func(s *modLogSite) int64 {
		target := uniqueLinkOwnerID()
		for i := range 12 {
			action := modrecords.ActionMute
			if i == 9 || i == 10 {
				action = modrecords.ActionDelete
			}
			recordModeration(s.bot, s.rule(target, action))
		}
		return target
	}

	t.Run("the rest of a minute becomes one line in a later one", func(t *testing.T) {
		s := newModLogSite(t)
		target := flood(s)
		if rows, posts := len(s.records(target)), len(s.posts()); rows != 12 || posts != 10 {
			t.Fatalf("rows = %d, posts = %d, want 12 and 10", rows, posts)
		}
		// Admin posts are not capped.
		e := s.rule(target, modrecords.ActionBan)
		e.ActorKind, e.Source = modrecords.ActorAdmin, modrecords.SourceCommand
		recordModeration(s.bot, e)
		if posts := s.posts(); len(posts) != 11 || !strings.Contains(posts[10], "#BAN\n") {
			t.Fatalf("posts = %q", posts)
		}
		s.now = s.now.Add(time.Minute)
		recordModeration(s.bot, s.rule(target, modrecords.ActionKick))
		recordModeration(s.bot, s.rule(target, modrecords.ActionKick))
		posts := s.posts()
		want := s.header() + "and 2 more: 1 delete, 1 mute"
		if len(posts) != 14 || posts[11] != want || !strings.Contains(posts[12], "#AUTO_KICK") ||
			!strings.Contains(posts[13], "#AUTO_KICK") {
			t.Fatalf("posts = %q, want %q then two kicks", posts[11:], want)
		}
	})

	t.Run("two replicas post one summary and the flush needs no action", func(t *testing.T) {
		s := newModLogSite(t)
		flood(s)
		s.now = s.now.Add(time.Minute)
		other := newModuleTestBot(s.client)
		modFlushLogSummaries(context.Background(), s.bot)
		modFlushLogSummaries(context.Background(), other)
		posts := s.posts()
		if len(posts) != 11 || posts[10] != s.header()+"and 2 more: 1 delete, 1 mute" {
			t.Fatalf("posts = %q, want one summary", posts[10:])
		}
		if left := s.mr.Keys(); strings.Contains(strings.Join(left, " "), "logskip") {
			t.Fatalf("keys left = %v", left)
		}
	})

	t.Run("practice posts do not use up the count of real ones", func(t *testing.T) {
		s := newModLogSite(t)
		target := uniqueLinkOwnerID()
		practice := s.rule(target, modrecords.ActionDelete)
		practice.ActorKind, practice.Source, practice.Practice = modrecords.ActorAI, modrecords.SourceAISpam, true
		for range modLogPerMinute + 1 {
			recordModeration(s.bot, practice)
		}
		recordModeration(s.bot, s.rule(target, modrecords.ActionKick))
		posts := s.posts()
		if len(posts) != modLogPerMinute+1 || !strings.Contains(posts[modLogPerMinute], "#AUTO_KICK") {
			t.Fatalf("posts = %d %q, want the kick after ten practice posts", len(posts), posts)
		}
	})

	t.Run("only the first post of a minute takes the summary", func(t *testing.T) {
		s := newModLogSite(t)
		s.mr.HSet(modLogSkipKey(s.chat.Id), modrecords.ActionMute, "3")
		if err := s.mr.Set(modLogCountKey(s.chat.Id, s.now.Unix()/60), "1"); err != nil {
			t.Fatal(err)
		}
		recordModeration(s.bot, s.rule(uniqueLinkOwnerID(), modrecords.ActionKick))
		if posts := s.posts(); len(posts) != 1 || !strings.Contains(posts[0], "#AUTO_KICK") {
			t.Fatalf("posts = %q, want the kick alone", posts)
		}
	})

	t.Run("the summary and the post share one 2 s deadline", func(t *testing.T) {
		s := newModLogSite(t)
		client := &deadlineBotClient{moduleBotClient: s.client}
		s.bot.BotClient = client
		s.mr.HSet(modLogSkipKey(s.chat.Id), modrecords.ActionMute, "3")
		start := time.Now()
		recordModeration(s.bot, s.rule(uniqueLinkOwnerID(), modrecords.ActionKick))
		d := client.deadlines
		if len(d) != 2 || d[0].IsZero() || !d[0].Equal(d[1]) || d[0].After(start.Add(3*time.Second)) {
			t.Fatalf("send deadlines = %v, start %v", d, start)
		}
	})

	t.Run("a flush with no destination keeps the counts", func(t *testing.T) {
		s := newModLogSite(t)
		flood(s)
		if err := logchannels.SetCategory(s.chat.Id, logchannels.CategoryAutomated, false); err != nil {
			t.Fatal(err)
		}
		modFlushLogSummaries(context.Background(), s.bot)
		if err := logchannels.SetCategory(s.chat.Id, logchannels.CategoryAutomated, true); err != nil {
			t.Fatal(err)
		}
		modFlushLogSummaries(context.Background(), s.bot)
		if posts := s.posts(); len(posts) != 11 || posts[10] != s.header()+"and 2 more: 1 delete, 1 mute" {
			t.Fatalf("posts = %q, want the summary", posts[10:])
		}
	})

	t.Run("without Redis every post is made", func(t *testing.T) {
		s := newModLogSite(t)
		mreqSwap(t, &modLogRedis, func() *redis.Client { return nil })
		flood(s)
		modFlushLogSummaries(context.Background(), s.bot)
		if posts := len(s.posts()); posts != 12 {
			t.Fatalf("posts = %d, want 12", posts)
		}
	})
}
