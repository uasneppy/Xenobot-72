//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// TestBanReplyWipeButton: the reply of a ban command carries the button under its own rows, a custom
// message too, and only while something is remembered.
func TestBanReplyWipeButton(t *testing.T) {
	withModerationGoldenLocales(t)
	run := func(t *testing.T, seed []int64, text string, channel bool, call func(*gotgbot.Bot, *ext.Context) error, prepare func(*botSite)) (*botSite, []moduleBotCall) {
		t.Helper()
		withMiniredisServer(t)
		s := newModerationGoldenSite(t)
		lastMessagesSeed(t, s.chat.Id, moderationGoldenTarget.Id, s.now.Add(-time.Hour), seed...)
		if prepare != nil {
			prepare(s)
		}
		if err := call(s.bot, s.commandCtx(text, true, channel)); err != ext.EndGroups {
			t.Fatalf("%s = %v, want EndGroups", text, err)
		}
		return s, s.client.callsFor("sendMessage")
	}
	wipe := func(s *botSite, n int) string {
		return fmt.Sprintf("Видалити повідомлення користувача (%d)|wipe|v1|t=%d&u=42", n, s.now.Unix())
	}

	for _, tc := range []struct {
		name, text string
		call       func(*gotgbot.Bot, *ext.Context) error
		rows       int // of the reply, with the button
	}{
		{"ban", "/ban spam", bansModule.ban, 2},
		{"timed ban", "/tban 2h flood", bansModule.tBan, 1},
		{"dban", "/dban bad post", bansModule.dBan, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// /dban deletes message 303 itself, so it is not counted any more.
			s, sends := run(t, []int64{301, 302, 303}, tc.text, false, tc.call, nil)
			n := 3
			if tc.name == "dban" {
				n = 2
			}
			if len(sends) != 1 {
				t.Fatalf("replies = %d, want one", len(sends))
			}
			rows := staffKeyboardOf(sends[0].Params["reply_markup"])
			if got := buttonsOf(sends[0].Params["reply_markup"]); len(rows) != tc.rows || got[len(got)-1] != wipe(s, n) {
				t.Errorf("buttons = %q in %d rows, want %q last of %d", got, len(rows), wipe(s, n), tc.rows)
			}
			if len(s.client.callsFor("deleteMessages")) != 0 {
				t.Error("something was deleted without a press")
			}
		})
	}

	t.Run("a default ban time", func(t *testing.T) {
		s, sends := run(t, []int64{301}, "/ban spam", false, bansModule.ban, func(s *botSite) {
			cleanupModTuningChat(t, s.chat.Id)
			if r := applyDefaultBanSecs(t.Context(), s.chat.Id, 3600, 1); r != modTuningSaved {
				t.Fatalf("applyDefaultBanSecs = %v", r)
			}
		})
		if got := buttonsOf(sends[0].Params["reply_markup"]); len(got) != 1 || got[0] != wipe(s, 1) {
			t.Errorf("buttons = %q, want the one button", got)
		}
	})

	t.Run("a custom message keeps it", func(t *testing.T) {
		s, sends := run(t, []int64{301}, "/ban spam", false, bansModule.ban, func(s *botSite) {
			eventMsgStoreRow(t, s.chat.Id, "ban", "{first} is out", "", 0, []models.Button{{Name: "Site", Url: "https://example.org"}})
		})
		got := buttonsOf(sends[0].Params["reply_markup"])
		if len(got) != 3 || got[1] != wipe(s, 1) || !strings.HasPrefix(got[2], "Site|") {
			t.Errorf("buttons = %q, want Unban, the clean-up button and Site", got)
		}
	})

	t.Run("nothing remembered is today's reply", func(t *testing.T) {
		s, sends := run(t, nil, "/ban spam <b>", false, bansModule.ban, nil)
		if got := strings.ReplaceAll(legacyRequestJSON(t, sends[0]), strconv.FormatInt(s.chat.Id, 10), "<chat>"); got != goldenModerationBanReason {
			t.Errorf("reply changed\n got %q\nwant %q", got, goldenModerationBanReason)
		}
	})

	t.Run("no button for a kick or a channel", func(t *testing.T) {
		_, sends := run(t, []int64{301}, "/kick", false, bansModule.kick, nil)
		for _, b := range buttonsOf(sends[0].Params["reply_markup"]) {
			if strings.Contains(b, "|wipe|") {
				t.Errorf("a kick has the button %q", b)
			}
		}
		_, sends = run(t, []int64{301}, "/ban -1001234567890", true, bansModule.ban, func(s *botSite) {
			lastMessagesSeed(t, s.chat.Id, -1001234567890, s.now, 302)
		})
		for _, b := range buttonsOf(sends[0].Params["reply_markup"]) {
			if strings.Contains(b, "|wipe|") {
				t.Errorf("a channel's ban has the button %q", b)
			}
		}
	})
}

// wipeEnv is the report card environment with remembered messages of its member.
type wipeEnv struct {
	*reportEnv
	banned time.Time
	data   string
}

func newWipeEnv(t *testing.T, ids ...int64) *wipeEnv {
	t.Helper()
	e := &wipeEnv{reportEnv: newReportEnv(t), banned: deletionNow()}
	lastMessagesSeed(t, e.chat.Id, e.member.Id, e.banned.Add(-time.Minute), ids...)
	e.data = wipeRow(i18n.MustNewTranslator("en"), e.chat.Id, e.member.Id, false)[0].CallbackData
	return e
}

// reply is the ban reply the button is under, with an Unban button above it.
func (e *wipeEnv) reply() gotgbot.Message {
	return gotgbot.Message{
		MessageId: 700, Date: 1, Chat: e.chat, Text: "Mal<b> is banned",
		Entities: []gotgbot.MessageEntity{{Type: "bold", Offset: 0, Length: 3}},
		ReplyMarkup: &gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
			{{Text: "Unban", CallbackData: "unrestrict|v1|a=unban&u=1"}},
			{{Text: "Delete", CallbackData: e.data}},
		}},
	}
}

// tap presses data under msg and returns the one answer and whether it was an alert.
func (e *wipeEnv) tap(t *testing.T, from gotgbot.User, msg gotgbot.Message, data string) (string, bool) {
	t.Helper()
	before := len(e.raw.callsFor("answerCallbackQuery"))
	query := &gotgbot.CallbackQuery{Id: "cb", From: from, Data: data, Message: msg}
	if err := bansModule.wipeCallback(e.bot, ext.NewContext(e.bot, &gotgbot.Update{UpdateId: 9, CallbackQuery: query}, nil)); err != ext.EndGroups {
		t.Fatalf("wipeCallback = %v, want EndGroups", err)
	}
	answers := e.raw.callsFor("answerCallbackQuery")[before:]
	if len(answers) != 1 {
		t.Fatalf("%q was answered %d times, want once", data, len(answers))
	}
	alert, _ := answers[0].Params["show_alert"].(bool)
	return fmt.Sprint(answers[0].Params["text"]), alert
}

func (e *wipeEnv) edits() (n int) {
	for _, m := range []string{"editMessageText", "editMessageCaption", "editMessageReplyMarkup"} {
		n += len(e.raw.callsFor(m))
	}
	return n
}

func (e *wipeEnv) wantDeleted(t *testing.T, want ...[]int64) {
	t.Helper()
	if got := bulkDeletes(t, e.raw.callsFor("deleteMessages")); !slices.EqualFunc(got, want, slices.Equal[[]int64]) {
		t.Fatalf("deleteMessages = %v, want %v", got, want)
	}
}

func TestWipePress(t *testing.T) {
	t.Run("deletes them once, with their albums, and says so", func(t *testing.T) {
		e := newWipeEnv(t, 505, 507, 510)
		withForgetting(t, e.chat.Id)
		for _, id := range []int64{507, 508} { // 508 was sent later and was not remembered
			modAlbumAdd(e.chat.Id, "a1", id, e.member.Id)
		}
		// Unbanned since, the member wrote again.
		lastMessagesSeed(t, e.chat.Id, e.member.Id, e.banned.Add(time.Minute), 600)
		lastMessagesSeed(t, e.chat.Id, e.users[0].Id, e.banned, 511)

		answer, alert := e.tap(t, e.admin, e.reply(), e.data)
		if answer != "Their last messages were deleted: 4." || alert {
			t.Errorf("answer = %q alert %v", answer, alert)
		}
		e.wantDeleted(t, []int64{505, 507, 508, 510})
		wantLastMessages(t, e.chat.Id, e.member.Id, 600)
		wantLastMessages(t, e.chat.Id, e.users[0].Id, 511)
		wantForgotten(t, e.chat.Id, []int64{505, 507, 508, 510}, 600, 511)
		text, buttons := e.lastCard(t)
		if text != "<b>Mal</b>&lt;b&gt; is banned\n\nTheir last messages were deleted: 4." || !slices.Equal(buttons, []string{"Unban|unrestrict|v1|a=unban&u=1"}) {
			t.Errorf("edited to %q %q", text, buttons)
		}
		rows := e.records(t)
		if len(rows) != 1 || rows[0].Action != modrecords.ActionDelete || rows[0].Source != modrecords.SourceCommand ||
			rows[0].ActorKind != modrecords.ActorAdmin || rows[0].ActorID != e.admin.Id || rows[0].Reason != "Clean-up after a ban, messages: 4" {
			t.Errorf("records = %+v, want one deletion by the admin", rows)
		}

		// The same button on an old copy of the message.
		answer, alert = e.tap(t, e.admin, e.reply(), e.data)
		if !strings.HasPrefix(answer, "There is nothing left to delete") || !alert || len(e.records(t)) != 1 {
			t.Errorf("a second press: %q alert %v, records %d", answer, alert, len(e.records(t)))
		}
		e.wantDeleted(t, []int64{505, 507, 508, 510})
		if edits := e.raw.callsFor("editMessageReplyMarkup"); len(edits) != 1 || len(buttonsOf(edits[0].Params["reply_markup"])) != 1 {
			t.Errorf("edits = %+v, want the used button gone", edits)
		}
	})

	t.Run("two presses at once", func(t *testing.T) {
		e := newWipeEnv(t, 505, 507)
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				query := &gotgbot.CallbackQuery{Id: "cb", From: e.admin, Data: e.data, Message: e.reply()}
				_ = bansModule.wipeCallback(e.bot, ext.NewContext(e.bot, &gotgbot.Update{UpdateId: 9, CallbackQuery: query}, nil))
			})
		}
		wg.Wait()
		e.wantDeleted(t, []int64{505, 507})
		if rows := e.records(t); len(rows) != 1 {
			t.Errorf("records = %d, want one", len(rows))
		}
	})

	t.Run("more than 100 with their albums", func(t *testing.T) {
		var ids []int64
		for id := int64(1000); id < 1050; id++ {
			ids = append(ids, id)
		}
		e := newWipeEnv(t, ids...)
		for i, id := range ids {
			for _, item := range []int64{id, id + 1000, id + 2000} {
				modAlbumAdd(e.chat.Id, fmt.Sprintf("g%d", i), item, e.member.Id)
			}
		}
		e.tap(t, e.admin, e.reply(), e.data)
		got := bulkDeletes(t, e.raw.callsFor("deleteMessages"))
		if len(got) != 2 || len(got[0]) != 100 || len(got[1]) != 50 {
			t.Errorf("calls = %d, want 100 and 50 IDs", len(got))
		}
	})

	t.Run("an anonymous admin is not named", func(t *testing.T) {
		e := newWipeEnv(t, 505)
		e.client.members[fmt.Sprint(e.admin.Id)] = reportAdminJSON(e.admin.Id, true, true, true)
		e.tap(t, e.admin, e.reply(), e.data)
		if rows := e.records(t); len(rows) != 1 || rows[0].ActorKind != modrecords.ActorAnonAdmin || rows[0].ActorID != 0 {
			t.Errorf("records = %+v, want an anonymous admin", rows)
		}
	})

	t.Run("a photo reply gets the line in its caption", func(t *testing.T) {
		e := newWipeEnv(t, 505)
		msg := e.reply()
		msg.Text, msg.Entities, msg.Caption, msg.Photo = "", nil, "Out", []gotgbot.PhotoSize{{FileId: "f"}}
		e.tap(t, e.admin, msg, e.data)
		edits := e.raw.callsFor("editMessageCaption")
		if len(edits) != 1 || edits[0].Params["caption"] != "Out\n\nTheir last messages were deleted: 1." {
			t.Errorf("caption edits = %+v", edits)
		}
	})

	t.Run("a slow deletion is still shown", func(t *testing.T) {
		e := newWipeEnv(t, 505)
		mreqSwap(t, &wipeTimeout, time.Second)
		e.hook(func(method string) {
			if method == "deleteMessages" {
				time.Sleep(1100 * time.Millisecond)
			}
		})
		e.tap(t, e.admin, e.reply(), e.data)
		if text, _ := e.lastCard(t); !strings.Contains(text, "deleted: 1") {
			t.Errorf("edited to %q", text)
		}
	})

	t.Run("no room for the line still takes the button away", func(t *testing.T) {
		e := newWipeEnv(t, 505)
		e.client.fail["editMessageText"] = &gotgbot.TelegramError{Code: 400, Description: "Bad Request: MESSAGE_TOO_LONG"}
		if answer, alert := e.tap(t, e.admin, e.reply(), e.data); alert || !strings.Contains(answer, "deleted: 1") {
			t.Errorf("answer = %q alert %v", answer, alert)
		}
		if edits := e.raw.callsFor("editMessageReplyMarkup"); len(edits) != 1 || len(buttonsOf(edits[0].Params["reply_markup"])) != 1 {
			t.Errorf("edits = %+v, want the button gone", edits)
		}
	})
}

// TestWipePressRefused: a press that may not or cannot delete changes nothing, and the button works later.
func TestWipePressRefused(t *testing.T) {
	refused := func(t *testing.T, e *wipeEnv, from gotgbot.User, msg gotgbot.Message, data, want string) {
		t.Helper()
		answer, alert := e.tap(t, from, msg, data)
		if !strings.Contains(answer, want) || !alert {
			t.Errorf("answer = %q alert %v, want %q", answer, alert, want)
		}
		if e.edits() != 0 || len(e.records(t)) != 0 {
			t.Error("something was edited or recorded")
		}
		wantLastMessages(t, e.chat.Id, e.member.Id, 505, 506)
	}
	for _, tc := range []struct {
		name, want string
		prepare    func(e *wipeEnv)
	}{
		{"a member", "You lack the right to delete messages", func(e *wipeEnv) { e.client.members[fmt.Sprint(e.admin.Id)] = memberJSON(e.admin, "member") }},
		{"an admin without the right", "You lack the right to delete messages", func(e *wipeEnv) {
			e.client.members[fmt.Sprint(e.admin.Id)] = reportAdminJSON(e.admin.Id, true, false, false)
		}},
		{"an unknown answer", "Could not check", func(e *wipeEnv) { e.client.fail["getChatMember"] = errors.New("timeout") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newWipeEnv(t, 505, 506)
			tc.prepare(e)
			refused(t, e, e.admin, e.reply(), e.data, tc.want)
			e.wantDeleted(t)
		})
	}

	t.Run("a bot without the right", func(t *testing.T) {
		e := newWipeEnv(t, 505, 506)
		e.client.members[fmt.Sprint(e.bot.Id)] = reportAdminJSON(e.bot.Id, true, false, false)
		seedCallbackAdmins(t, e.chat.Id, gotgbot.MergedChatMember{Status: "administrator", User: e.bot.User, CanRestrictMembers: true})
		refused(t, e, e.admin, e.reply(), e.data, "I lack the right to delete messages")
		e.wantDeleted(t)
	})

	t.Run("Telegram deletes nothing", func(t *testing.T) {
		e := newWipeEnv(t, 505, 506)
		for _, method := range []string{"deleteMessages", "deleteMessage"} {
			e.client.fail[method] = &gotgbot.TelegramError{Code: 400, Description: "Bad Request: message can't be deleted"}
		}
		refused(t, e, e.admin, e.reply(), e.data, "None of these messages were deleted")
		clear(e.client.fail)
		if answer, _ := e.tap(t, e.admin, e.reply(), e.data); !strings.Contains(answer, "deleted: 2") {
			t.Errorf("the button after a failure: %q", answer)
		}
	})

	t.Run("Redis does not answer", func(t *testing.T) {
		e := newWipeEnv(t, 505, 506)
		client := modRedisClient
		dead := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: -1})
		t.Cleanup(func() { _ = dead.Close() })
		mreqSwap(t, &modRedisClient, func() *redis.Client { return dead })
		answer, alert := e.tap(t, e.admin, e.reply(), e.data)
		if !strings.Contains(answer, "None of these messages were deleted") || !alert || e.edits() != 0 {
			t.Errorf("answer = %q alert %v edits %d, want the button left for later", answer, alert, e.edits())
		}
		e.wantDeleted(t)
		modRedisClient = client
		if answer, _ := e.tap(t, e.admin, e.reply(), e.data); !strings.Contains(answer, "deleted: 2") {
			t.Errorf("the button after Redis is back: %q", answer)
		}
	})

	t.Run("forged data and places", func(t *testing.T) {
		e := newWipeEnv(t, 505, 506)
		field := func(k, v string) string {
			fields := map[string]string{"u": fmt.Sprint(e.member.Id), "t": fmt.Sprint(e.banned.Unix())}
			if fields[k] = v; v == "" {
				delete(fields, k)
			}
			return encodeCallbackData(wipeCallbackNamespace, fields)
		}
		for _, data := range []string{
			"wipe|v1|", "wipe|v2|u=1&t=1", "wipe|", field("u", ""), field("t", ""), field("u", "-1005"), field("u", "0"),
			field("u", "+7"), field("u", "x"), field("t", "-1"), field("t", "0"), field("x", "1"), field("c", "5"),
			field("c", fmt.Sprint(e.chat.Id)), // the group itself is not its log channel
		} {
			refused(t, e, e.admin, e.reply(), data, "")
		}
		for _, chat := range []gotgbot.Chat{{Id: e.admin.Id, Type: "private"}, {Id: uniqueModuleChatID(), Type: "channel"}} {
			msg := e.reply()
			msg.Chat = chat
			refused(t, e, e.admin, msg, e.data, "")
		}
		// Another group's button finds nothing of this one.
		msg := e.reply()
		msg.Chat = gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup"}
		e.tap(t, e.admin, msg, e.data)
		wantLastMessages(t, e.chat.Id, e.member.Id, 505, 506)
		e.wantDeleted(t)
	})
}

// deleteScript answers the deletion requests of a press with the errors of its lists, one by one, and lets
// every request after them through.
type deleteScript struct {
	gotgbot.BotClient
	bulk, single []error
	asked        int
}

func (c *deleteScript) RequestWithContext(
	ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts,
) (json.RawMessage, error) {
	script := map[string]*[]error{"deleteMessages": &c.bulk, "deleteMessage": &c.single}[method]
	if script != nil {
		c.asked++
		if len(*script) > 0 {
			err := (*script)[0]
			if *script = (*script)[1:]; err != nil {
				return nil, err
			}
		}
	}
	return c.BotClient.RequestWithContext(ctx, token, method, params, opts)
}

// TestWipePressInterrupted: messages Telegram did not delete for a passing reason stay under the button,
// and a rate limit or an outage is not met with one more request per message.
func TestWipePressInterrupted(t *testing.T) {
	refused := &gotgbot.TelegramError{Code: 400, Description: "Bad Request: message can't be deleted"}
	limited := &gotgbot.TelegramError{Code: 429, Description: "Too Many Requests: retry after 30"}
	script := func(t *testing.T, bulk, single []error) (*wipeEnv, *deleteScript) {
		e := newWipeEnv(t, 505, 506, 507, 508)
		c := &deleteScript{BotClient: e.bot.BotClient, bulk: bulk, single: single}
		e.bot.BotClient = c
		return e, c
	}

	t.Run("part of them", func(t *testing.T) {
		// 505 goes, 506 cannot be deleted, 507 meets the rate limit.
		e, _ := script(t, []error{refused}, []error{nil, refused, limited})
		answer, alert := e.tap(t, e.admin, e.reply(), e.data)
		if answer != "Their last messages were deleted: 1." || alert {
			t.Errorf("answer = %q alert %v", answer, alert)
		}
		text, buttons := e.lastCard(t)
		if !strings.Contains(text, "deleted: 1") || !slices.Equal(buttons, []string{"Unban|unrestrict|v1|a=unban&u=1", "Delete their last messages (2)|" + e.data}) {
			t.Errorf("edited to %q %q, want the button for the two left", text, buttons)
		}
		wantLastMessages(t, e.chat.Id, e.member.Id, 507, 508)
		if answer, _ := e.tap(t, e.admin, e.reply(), e.data); !strings.Contains(answer, "deleted: 2") {
			t.Errorf("a second press: %q", answer)
		}
		e.wantDeleted(t, []int64{507, 508})
		wantLastMessages(t, e.chat.Id, e.member.Id)
	})

	for name, tc := range map[string]struct {
		err   error
		asked int
	}{
		"a rate limit": {limited, 1},
		"an outage":    {errors.New("timeout"), 2},
	} {
		t.Run(name, func(t *testing.T) {
			e, c := script(t, []error{tc.err}, []error{tc.err, tc.err, tc.err, tc.err})
			if answer, alert := e.tap(t, e.admin, e.reply(), e.data); !strings.Contains(answer, "None of these messages") || !alert {
				t.Errorf("answer = %q alert %v", answer, alert)
			}
			if c.asked != tc.asked || e.edits() != 0 {
				t.Errorf("requests = %d edits = %d, want %d and none", c.asked, e.edits(), tc.asked)
			}
			wantLastMessages(t, e.chat.Id, e.member.Id, 505, 506, 507, 508)
		})
	}
}

// TestBanThenCleanUp is the whole path through the dispatcher: a member writes, an admin bans them by
// replying to one of the messages and presses the button the bot drew.
func TestBanThenCleanUp(t *testing.T) {
	env := newAlbumEnv(t, "none", "mute")
	LoadBans(env.dispatcher)
	env.bot.BotClient = &correctClient{BotClient: env.bot.BotClient, fail: map[string]error{}, members: map[string]string{
		fmt.Sprint(env.issuer.Id): reportAdminJSON(env.issuer.Id, true, true, false),
	}}
	seedCallbackAdmins(t, env.group,
		gotgbot.MergedChatMember{Status: "administrator", User: env.issuer, CanRestrictMembers: true, CanDeleteMessages: true},
		gotgbot.MergedChatMember{Status: "administrator", User: env.bot.User, CanRestrictMembers: true, CanDeleteMessages: true})
	member, other := env.member(), env.member()
	ad := env.message(member, "buy now")
	env.process(ad)
	env.process(env.message(other, "what is this"))
	ids := append([]int64{ad.Message.MessageId}, env.album(member, "a1", 2)...)

	ban := env.message(env.issuer, "/ban")
	ban.Message.Entities = []gotgbot.MessageEntity{{Type: "bot_command", Offset: 0, Length: 4}}
	ban.Message.ReplyToMessage = ad.Message
	env.process(ban)
	replies := env.callsTo("sendMessage", env.group)
	if len(replies) != 1 {
		t.Fatalf("replies = %d, want the ban's", len(replies))
	}
	keyboard := staffKeyboardOf(replies[0].Params["reply_markup"])
	if len(keyboard) != 2 {
		t.Fatalf("buttons = %v, want Unban and the clean-up button: %v", keyboard, replies[0].Params)
	}
	press := func() {
		env.process(&gotgbot.Update{UpdateId: env.updateID(), CallbackQuery: &gotgbot.CallbackQuery{
			Id: "cb", From: env.issuer, Data: keyboard[1][0].CallbackData,
			Message: gotgbot.Message{
				MessageId: 900, Date: 1, Chat: env.groupChat, Text: "banned", ReplyMarkup: &gotgbot.InlineKeyboardMarkup{InlineKeyboard: keyboard},
			},
		}})
	}
	press()
	env.wantAlbumDeletes(t, ids)
	press()
	env.wantAlbumDeletes(t, ids) // once
	if got := env.answerCount(); got != 2 {
		t.Errorf("answers = %d, want one per press", got)
	}
}

// TestAISpamPostWipeButton: Ban under the AI post leaves the button there, and it works from the log
// channel through the dispatcher.
func TestAISpamPostWipeButton(t *testing.T) {
	e := newCorrectEnv(t)
	LoadBans(e.dispatcher)
	record, post := e.deletion(t, 0)
	lastMessagesSeed(t, e.chat.Id, e.member.Id, deletionNow().Add(-time.Minute), 41, 42)
	keyboard := post.Params["reply_markup"]
	ban := ""
	for _, b := range settingsAllButtons(staffKeyboardOf(keyboard)) {
		if strings.Contains(b.CallbackData, "a="+spamBan) {
			ban = b.CallbackData
		}
	}
	if ban == "" {
		t.Fatalf("the post of record %d has no Ban: %v", record.ID, buttonsOf(keyboard))
	}
	e.press(t, e.admin, e.logChat(), keyboard, ban)
	edit := e.botSite.client.callsFor("editMessageReplyMarkup")
	left := edit[len(edit)-1].Params["reply_markup"]
	buttons := settingsAllButtons(staffKeyboardOf(left))
	if len(buttons) == 0 {
		t.Fatal("no button is left after the ban")
	}
	wipe := buttons[len(buttons)-1]
	if wipe.Text != "Delete their last messages (2)" || !strings.HasPrefix(wipe.CallbackData, "wipe|v1|") {
		t.Fatalf("last button = %+v, want the clean-up button", wipe)
	}

	if answer := e.press(t, e.admin, e.logChat(), left, wipe.CallbackData); !strings.Contains(answer, "You lack the right to delete messages") {
		t.Errorf("an admin without the delete right: %q", answer)
	}
	e.client.members[fmt.Sprint(e.admin.Id)] = reportAdminJSON(e.admin.Id, true, true, false)
	if answer := e.press(t, e.admin, gotgbot.Chat{Id: uniqueModuleChatID(), Type: "channel"}, left, wipe.CallbackData); !strings.Contains(answer, "Invalid") {
		t.Errorf("another channel: %q", answer)
	}
	if calls := e.callsTo("deleteMessages", e.chat.Id); len(calls) != 0 {
		t.Fatalf("deleted %v too early", calls)
	}
	if answer := e.press(t, e.admin, e.logChat(), left, wipe.CallbackData); !strings.Contains(answer, "deleted: 2") {
		t.Errorf("answer = %q", answer)
	}
	if got := bulkDeletes(t, e.callsTo("deleteMessages", e.chat.Id)); len(got) != 1 || !slices.Equal(got[0], []int64{41, 42}) {
		t.Errorf("deleted %v, want 41 and 42 in the group", got)
	}
}

func TestWipeTextsFit(t *testing.T) {
	withRealLocales(t)
	units := func(s string) int { return len(utf16.Encode([]rune(s))) }
	for _, code := range []string{"en", "es", "fr", "hi", "id", "pt", "ru", "uk"} {
		tr := i18n.MustNewTranslator(code)
		params := i18n.TranslationParams{"n": 999}
		for _, key := range []string{"bans_wipe_button", "bans_wipe_done", "bans_wipe_nothing", "bans_wipe_failed", "bans_wipe_reason"} {
			limit := 200 // an answer to a press
			if key == "bans_wipe_button" {
				limit = 64
			}
			text := settingsText(tr, key, params)
			if text == "" || units(text) > limit || strings.ContainsAny(text, "{}<>&") {
				t.Errorf("%s %s = %q (%d units), want at most %d of plain text", code, key, text, units(text), limit)
			}
			if named := strings.Contains(text, "999"); named != (key != "bans_wipe_nothing" && key != "bans_wipe_failed") {
				t.Errorf("%s %s = %q, want the number where there is one", code, key, text)
			}
		}
	}

	withMiniredisServer(t)
	chatID, userID := int64(-1009999999999), int64(999999999999)
	lastMessagesSeed(t, chatID, userID, deletionNow(), 1)
	for _, inLog := range []bool{false, true} {
		if data := wipeRow(i18n.MustNewTranslator("en"), chatID, userID, inLog)[0].CallbackData; data == "" || len(data) > 64 {
			t.Errorf("callback data = %q (%d bytes)", data, len(data))
		}
	}
}
