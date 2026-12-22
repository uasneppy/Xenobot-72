//go:build testtools

package modules

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	dbcache "github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/reportcards"
	"github.com/uasneppy/Xenobot-72/xenobot/db/reports"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

const reportTestCard = 9001 // the message ID the fake answers every send with

type reportEnv struct {
	client *correctClient
	raw    *moduleBotClient
	bot    *gotgbot.Bot
	chat   gotgbot.Chat
	admin  gotgbot.User // may restrict and delete
	member gotgbot.User // the reported one
	users  []gotgbot.User
}

// reportAdminJSON is a live administrator record with the given rights.
func reportAdminJSON(id int64, restrict, remove, anonymous bool) string {
	return fmt.Sprintf(`{"status":"administrator","user":{"id":%d,"is_bot":false,"first_name":"Ada"},`+
		`"is_anonymous":%t,"can_restrict_members":%t,"can_delete_messages":%t}`, id, anonymous, restrict, remove)
}

func newReportEnv(t *testing.T) *reportEnv {
	t.Helper()
	withRealLocales(t)
	_, rdb := withChatRedis(t)
	mreqSwap(t, &modRedisClient, func() *redis.Client { return rdb })
	e := &reportEnv{
		raw:   newModuleBotClient(),
		chat:  gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Report Card", Username: "reportcard"},
		admin: gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Ada"},
	}
	e.member = gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Mal<b>"}
	for _, name := range []string{"Uma", "Vic", "Wes", "Xan"} {
		e.users = append(e.users, gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: name})
	}
	bot := newModuleTestBot(e.raw)
	e.client = &correctClient{BotClient: bot.BotClient, fail: map[string]error{}, members: map[string]string{
		fmt.Sprint(e.admin.Id):  reportAdminJSON(e.admin.Id, true, true, false),
		fmt.Sprint(e.member.Id): memberJSON(e.member, "member"),
	}}
	bot.BotClient = e.client
	e.bot = bot
	if err := lang.ChangeGroupLanguage(e.chat.Id, "en"); err != nil {
		t.Fatalf("ChangeGroupLanguage: %v", err)
	}
	ids := []int64{e.admin.Id, e.member.Id}
	for _, u := range append([]gotgbot.User{e.admin, e.member}, e.users...) {
		if err := db.DB.Create(&models.User{UserId: u.Id, Name: u.FirstName}).Error; err != nil {
			t.Fatalf("create user: %v", err)
		}
		ids = append(ids, u.Id)
	}
	chatID := e.chat.Id
	botSiteWarnsCleanup(t, chatID)
	t.Cleanup(func() {
		db.DB.Where("report_id IN (?)", db.DB.Model(&models.ChatReport{}).Select("id").Where("chat_id = ?", chatID)).
			Delete(&models.ChatReportVote{})
		for _, model := range []any{&models.ChatReport{}, &models.ChatModRecord{}, &models.ReportChatSettings{}, &models.Chat{}} {
			db.DB.Where("chat_id = ?", chatID).Delete(model)
		}
		db.DB.Where("user_id IN ?", ids).Delete(&models.User{})
		dbcache.ResetLocalForTest()
	})
	return e
}

// report sends /report as from, replying to message msgID of the member.
func (e *reportEnv) report(t *testing.T, from gotgbot.User, msgID int64) {
	t.Helper()
	ctx := newReportReplyContext(e.bot, e.chat, from, e.member, "/report")
	ctx.EffectiveMessage.ReplyToMessage.MessageId = msgID
	if err := reportsModule.report(e.bot, ctx); err != ext.EndGroups {
		t.Fatalf("report error = %v, want EndGroups", err)
	}
}

func (e *reportEnv) row(t *testing.T) models.ChatReport {
	t.Helper()
	var row models.ChatReport
	if err := db.DB.Where("chat_id = ?", e.chat.Id).Order("id DESC").Take(&row).Error; err != nil {
		t.Fatalf("read report: %v", err)
	}
	return row
}

// press taps a card button as from on the card message and returns the answer's text.
func (e *reportEnv) press(t *testing.T, from gotgbot.User, chat gotgbot.Chat, cardID int64, data string) string {
	t.Helper()
	before := len(e.raw.callsFor("answerCallbackQuery"))
	query := &gotgbot.CallbackQuery{
		Id: "cb", From: from, Data: data,
		Message: gotgbot.Message{MessageId: cardID, Date: 1, Chat: chat},
	}
	ctx := ext.NewContext(e.bot, &gotgbot.Update{UpdateId: 9, CallbackQuery: query}, nil)
	if err := reportsModule.markResolvedButtonHandler(e.bot, ctx); err != nil && !errors.Is(err, ext.EndGroups) {
		t.Fatalf("press error = %v", err)
	}
	answers := e.raw.callsFor("answerCallbackQuery")[before:]
	if len(answers) != 1 {
		t.Fatalf("%q was answered %d times, want once", data, len(answers))
	}
	text, _ := answers[0].Params["text"].(string)
	return text
}

func (e *reportEnv) act(t *testing.T, from gotgbot.User, action string) string {
	t.Helper()
	return e.press(t, from, e.chat, reportTestCard, reportCardData(action, e.row(t).ID))
}

func (e *reportEnv) lastCard(t *testing.T) (text string, buttons []string) {
	t.Helper()
	edits := e.raw.callsFor("editMessageText")
	if len(edits) == 0 {
		t.Fatal("the card was not edited")
	}
	last := edits[len(edits)-1]
	return fmt.Sprint(last.Params["text"]), buttonsOf(last.Params["reply_markup"])
}

func (e *reportEnv) punishCalls() int {
	n := 0
	for _, m := range []string{"banChatMember", "unbanChatMember", "restrictChatMember", "deleteMessage", "deleteMessages"} {
		n += len(e.raw.callsFor(m))
	}
	return n
}

func (e *reportEnv) records(t *testing.T) []modrecords.Record {
	t.Helper()
	rows, err := modrecords.ListForTarget(context.Background(), e.chat.Id, e.member.Id, 0, 20)
	if err != nil {
		t.Fatalf("ListForTarget: %v", err)
	}
	return rows
}

// TestReportCardGolden pins the card of a first report with the default threshold: today's text and
// mentions with the new buttons.
func TestReportCardGolden(t *testing.T) {
	e := newReportEnv(t)
	seedCallbackAdmins(t, e.chat.Id, gotgbot.MergedChatMember{Status: "administrator", User: e.admin})
	e.report(t, e.users[0], 505)
	sends := e.raw.callsFor("sendMessage")
	if len(sends) != 1 {
		t.Fatalf("sendMessage calls = %d, want the card alone", len(sends))
	}
	id := e.row(t).ID
	got := legacyRequestJSON(t, sends[0])
	for old, mark := range map[int64]string{e.chat.Id: "<chat>", e.users[0].Id: "<reporter>", e.member.Id: "<member>", e.admin.Id: "<admin>"} {
		got = strings.ReplaceAll(got, strconv.FormatInt(old, 10), mark)
	}
	got = strings.ReplaceAll(got, "i="+strconv.FormatInt(id, 10), "i=<report>")
	if got != goldenReportCard {
		t.Errorf("card changed\n got %s\nwant %s", got, goldenReportCard)
	}
	if card := e.row(t); card.CardMessageID != reportTestCard || card.TargetID != e.member.Id || card.PingedAt == nil {
		t.Errorf("row = %+v, want the card stored and pinged", card)
	}
}

func TestReportVotes(t *testing.T) {
	e := newReportEnv(t)
	e.report(t, e.users[0], 505)
	e.report(t, e.users[0], 505) // the same member again
	if n := len(e.raw.callsFor("sendMessage")) + len(e.raw.callsFor("editMessageText")); n != 1 {
		t.Fatalf("a repeat sent %d messages or edits in all, want the card alone", n)
	}
	e.report(t, e.users[1], 505)
	if n := len(e.raw.callsFor("sendMessage")); n != 1 {
		t.Fatalf("sendMessage calls = %d, want no second card", n)
	}
	text, buttons := e.lastCard(t)
	if !strings.Contains(text, "Reported by 2 people") || !strings.Contains(text, "Uma") || len(buttons) < 8 {
		t.Errorf("card = %q %v, want the count, the first reporter and the buttons", text, buttons)
	}
	// A card an admin deleted is replaced by a new one, which keeps the votes coming.
	e.client.fail["editMessageText"] = &gotgbot.TelegramError{Code: 400, Description: "Bad Request: message to edit not found"}
	e.report(t, e.users[3], 505)
	delete(e.client.fail, "editMessageText")
	if n := len(e.raw.callsFor("sendMessage")); n != 2 {
		t.Fatalf("sendMessage calls = %d, want a new card for a deleted one", n)
	}
	// A closed report opens a new card.
	e.act(t, e.admin, reportActResolved)
	e.report(t, e.users[2], 505)
	if n := len(e.raw.callsFor("sendMessage")); n != 3 {
		t.Errorf("sendMessage calls = %d, want a new card after the old one closed", n)
	}
}

func TestReportAtOnce(t *testing.T) {
	e := newReportEnv(t)
	var wg sync.WaitGroup
	for i := range 2 {
		wg.Go(func() { e.report(t, e.users[i], 505) })
	}
	wg.Wait()
	cards := 0
	for _, call := range e.raw.callsFor("sendMessage") {
		if call.Params["reply_markup"] != nil {
			cards++
		}
	}
	var reports, votes int64
	db.DB.Model(&models.ChatReport{}).Where("chat_id = ?", e.chat.Id).Count(&reports)
	db.DB.Model(&models.ChatReportVote{}).Where("report_id = ?", e.row(t).ID).Count(&votes)
	if cards != 1 || reports != 1 || votes != 2 {
		t.Errorf("cards=%d reports=%d votes=%d, want 1, 1, 2", cards, reports, votes)
	}
}

func TestReportLimit(t *testing.T) {
	e := newReportEnv(t)
	for i := range 4 {
		e.report(t, e.users[0], int64(600+i))
	}
	if sends, deletes := len(e.raw.callsFor("sendMessage")), e.raw.callsFor("deleteMessage"); sends != 3 ||
		len(deletes) != 1 || fmt.Sprint(deletes[0].Params["message_id"]) != "101" {
		t.Errorf("sends=%d deletes=%v, want 3 cards and the fourth command deleted", sends, deletes)
	}
	e.report(t, e.users[1], 700)
	if n := len(e.raw.callsFor("sendMessage")); n != 4 {
		t.Errorf("another member's report sent %d messages in all, want 4", n)
	}

	mreqSwap(t, &modRedisClient, func() *redis.Client { return nil })
	for i := range 4 {
		e.report(t, e.users[0], int64(800+i))
	}
	if n := len(e.raw.callsFor("sendMessage")); n != 8 {
		t.Errorf("without Redis %d cards in all, want no limit", n)
	}
}

func TestReportPingAfter(t *testing.T) {
	e := newReportEnv(t)
	seedCallbackAdmins(t, e.chat.Id, gotgbot.MergedChatMember{Status: "administrator", User: e.admin})
	if err := reports.SetPingAfter(context.Background(), e.chat.Id, 3); err != nil {
		t.Fatalf("SetPingAfter: %v", err)
	}
	mention := "tg://user?id=" + strconv.FormatInt(e.admin.Id, 10)
	e.report(t, e.users[0], 505)
	e.report(t, e.users[1], 505)
	sends := e.raw.callsFor("sendMessage")
	if len(sends) != 1 || strings.Contains(fmt.Sprint(sends[0].Params["text"]), mention) {
		t.Fatalf("below the threshold: %v, want one card with no mention", sends)
	}
	e.report(t, e.users[2], 505)
	e.report(t, e.users[3], 505)
	sends = e.raw.callsFor("sendMessage")
	if len(sends) != 2 {
		t.Fatalf("sendMessage calls = %d, want the card and one ping", len(sends))
	}
	reply := fmt.Sprint(sends[1].Params["reply_parameters"])
	if text := fmt.Sprint(sends[1].Params["text"]); !strings.Contains(text, mention) || !strings.Contains(text, "3") ||
		!strings.Contains(reply, "9001") || sends[1].Params["reply_markup"] != nil {
		t.Errorf("ping = %v, want one short reply to the card with the mention", sends[1].Params)
	}
}

func TestReportWithoutTables(t *testing.T) {
	e := newReportEnv(t)
	const name = "test:fail_chat_reports"
	err := db.DB.Callback().Create().Before("gorm:create").Register(name, func(tx *gorm.DB) {
		if tx.Statement.Table == "chat_reports" {
			_ = tx.AddError(errors.New("database is down"))
		}
	})
	if err != nil {
		t.Fatalf("register callback: %v", err)
	}
	t.Cleanup(func() { _ = db.DB.Callback().Create().Remove(name) })
	seedCallbackAdmins(t, e.chat.Id, gotgbot.MergedChatMember{Status: "administrator", User: e.admin})

	e.report(t, e.users[0], 505)
	sends := e.raw.callsFor("sendMessage")
	if len(sends) != 1 {
		t.Fatalf("sendMessage calls = %d, want today's card", len(sends))
	}
	buttons := buttonsOf(sends[0].Params["reply_markup"])
	if !strings.Contains(fmt.Sprint(sends[0].Params["text"]), "tg://user?id="+strconv.FormatInt(e.admin.Id, 10)) ||
		!strings.Contains(strings.Join(buttons, " "), "report|v1|a=kick") {
		t.Errorf("card = %v, want the v1 card with its mentions", sends[0].Params)
	}
}

func TestReportActions(t *testing.T) {
	type want struct {
		calls  map[string]int
		closed bool
		record string // action of the one record, "" for none
		line   string
	}
	for _, tc := range []struct {
		action string
		want   want
	}{
		{reportActMute, want{map[string]int{"restrictChatMember": 1, "sendMessage": 2}, true, "mute", "Muted for 1 hour by"}},
		{reportActWarn, want{map[string]int{"sendMessage": 2}, false, "warn", "Warned by"}},
		{reportActKick, want{map[string]int{"unbanChatMember": 1, "sendMessage": 1}, true, "kick", "Kicked by"}},
		{reportActBan, want{map[string]int{"banChatMember": 1, "sendMessage": 1}, true, "ban", "Banned by"}},
		{reportActDelete, want{map[string]int{"deleteMessage": 1, "sendMessage": 1}, false, "delete", "Message deleted by"}},
		{reportActResolved, want{map[string]int{"sendMessage": 1}, true, "", "Resolved by"}},
	} {
		t.Run(tc.action, func(t *testing.T) {
			e := newReportEnv(t)
			e.report(t, e.users[0], 505)
			e.act(t, e.admin, tc.action)
			for method, n := range tc.want.calls {
				if got := len(e.raw.callsFor(method)); got != n {
					t.Errorf("%s calls = %d, want %d", method, got, n)
				}
			}
			text, buttons := e.lastCard(t)
			if !strings.Contains(text, tc.want.line) || !strings.Contains(text, "Ada") {
				t.Errorf("card = %q, want %q and the admin", text, tc.want.line)
			}
			if closed := len(buttons) == 1; closed != tc.want.closed || (e.row(t).State == reportcards.StateClosed) != tc.want.closed {
				t.Errorf("buttons = %v state = %s, want closed %v", buttons, e.row(t).State, tc.want.closed)
			}
			rows := e.records(t)
			if tc.want.record == "" {
				if len(rows) != 0 {
					t.Errorf("records = %+v, want none", rows)
				}
				return
			}
			if len(rows) != 1 || rows[0].Action != tc.want.record || rows[0].Source != modrecords.SourceReport ||
				rows[0].ActorKind != modrecords.ActorAdmin || rows[0].ActorID != e.admin.Id {
				t.Fatalf("records = %+v, want one %s from the report by the admin", rows, tc.want.record)
			}
			if (tc.action == reportActMute || tc.action == reportActWarn) && rows[0].Reason != "Reported message" {
				t.Errorf("reason = %q, want Reported message", rows[0].Reason)
			}
			// The same button again does nothing.
			before := e.punishCalls()
			e.act(t, e.admin, tc.action)
			if e.punishCalls() != before || len(e.records(t)) != 1 {
				t.Error("a second press acted again")
			}
		})
	}
}

func TestReportActionRefused(t *testing.T) {
	e := newReportEnv(t)
	e.report(t, e.users[0], 505)
	row := e.row(t)
	all := []string{reportActMute, reportActWarn, reportActKick, reportActBan, reportActDelete, reportActResolved, reportActHistory}
	refused := func(t *testing.T, what string, press func(action string) string) {
		t.Helper()
		for _, action := range all {
			if answer := press(action); answer == "" {
				t.Errorf("%s: %s was answered with nothing", what, action)
			}
		}
		if e.punishCalls() != 0 || len(e.records(t)) != 0 || e.row(t).State != reportcards.StateOpen {
			t.Errorf("%s: something was done", what)
		}
	}
	refused(t, "a member", func(a string) string { return e.act(t, e.users[1], a) })
	other := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Elsewhere"}
	refused(t, "another chat", func(a string) string {
		return e.press(t, e.admin, other, reportTestCard, reportCardData(a, row.ID))
	})
	refused(t, "another message", func(a string) string {
		return e.press(t, e.admin, e.chat, reportTestCard+1, reportCardData(a, row.ID))
	})

	// Each button asks for the right of its command.
	e.client.members[fmt.Sprint(e.admin.Id)] = reportAdminJSON(e.admin.Id, false, false, false)
	for _, action := range []string{reportActMute, reportActWarn, reportActKick, reportActBan, reportActDelete} {
		e.act(t, e.admin, action)
	}
	if e.punishCalls() != 0 || len(e.records(t)) != 0 {
		t.Error("an admin without the right acted")
	}

	// A member promoted since the report is left alone, whatever the card says.
	e.client.members[fmt.Sprint(e.admin.Id)] = reportAdminJSON(e.admin.Id, true, true, false)
	e.client.members[fmt.Sprint(e.member.Id)] = reportAdminJSON(e.member.Id, true, true, false)
	for _, action := range []string{reportActMute, reportActWarn, reportActKick, reportActBan, reportActDelete} {
		e.act(t, e.admin, action)
	}
	if e.punishCalls() != 0 || len(e.records(t)) != 0 || e.row(t).State != reportcards.StateOpen {
		t.Error("an administrator was punished from a card")
	}
}

func TestReportActionFailureIsGivenBack(t *testing.T) {
	e := newReportEnv(t)
	e.report(t, e.users[0], 505)
	e.client.fail["banChatMember"] = &gotgbot.TelegramError{Code: 400, Description: "Bad Request: not enough rights"}
	e.act(t, e.admin, reportActBan)
	if row := e.row(t); row.State != reportcards.StateOpen || row.Actions != "" || len(e.records(t)) != 0 {
		t.Errorf("after a refused ban: state=%s actions=%q", row.State, row.Actions)
	}
	delete(e.client.fail, "banChatMember")
	// A card edit that fails changes nothing stored.
	e.client.fail["editMessageText"] = errors.New("boom")
	e.act(t, e.admin, reportActBan)
	if row := e.row(t); row.State != reportcards.StateClosed || !strings.Contains(row.Actions, "Banned by") {
		t.Errorf("after a failed edit: state=%s actions=%q", row.State, row.Actions)
	}
}

func TestReportAnonymousAdmin(t *testing.T) {
	e := newReportEnv(t)
	e.report(t, e.users[0], 505)
	e.client.members[fmt.Sprint(e.admin.Id)] = reportAdminJSON(e.admin.Id, true, true, true)
	e.act(t, e.admin, reportActWarn)
	e.act(t, e.admin, reportActBan)
	text, _ := e.lastCard(t)
	for _, call := range append(e.raw.callsFor("sendMessage"), e.raw.callsFor("editMessageText")...) {
		if s := fmt.Sprint(call.Params["text"]); strings.Contains(s, "Ada") || strings.Contains(s, strconv.FormatInt(e.admin.Id, 10)) {
			t.Errorf("an anonymous admin is named: %q", s)
		}
	}
	rows := e.records(t)
	if len(rows) != 2 || rows[0].ActorKind != modrecords.ActorAnonAdmin || rows[0].ActorID != 0 ||
		rows[1].ActorKind != modrecords.ActorAnonAdmin || !strings.Contains(text, "Banned by an admin") {
		t.Errorf("records = %+v card = %q", rows, text)
	}
}

func TestReportHistory(t *testing.T) {
	e := newReportEnv(t)
	ctx := context.Background()
	add := func(action string, practice, overturned bool) {
		t.Helper()
		id, err := modrecords.Add(ctx, modrecords.Record{
			ChatID: e.chat.Id, TargetID: e.member.Id, ActorKind: modrecords.ActorRule,
			Action: action, Source: modrecords.SourceFlood, Practice: practice,
		})
		if err != nil {
			t.Fatalf("Add: %v", err)
		}
		if overturned {
			if err := modrecords.Overturn(ctx, id); err != nil {
				t.Fatalf("Overturn: %v", err)
			}
		}
	}
	add(modrecords.ActionWarn, false, false)
	add(modrecords.ActionWarn, false, false)
	add(modrecords.ActionMute, false, false)
	add(modrecords.ActionWarn, true, false)
	add(modrecords.ActionBan, false, true)
	e.report(t, e.users[0], 505)
	answer := e.act(t, e.admin, reportActHistory)
	if answer != "Last 90 days: warns 2, mutes 1, kicks 0, bans 0." {
		t.Errorf("history = %q", answer)
	}
	if n := len(e.raw.callsFor("editMessageText")); n != 0 {
		t.Errorf("the card was edited %d times, want the record kept off the public card", n)
	}
}

const goldenReportCard = `{"chat_id":<chat>,"parse_mode":"HTML","reply_markup":{"inline_keyboard":[[{"text":"➡ Message","url":"https://t.me/reportcard/505"}],[{"text":"🔇 Mute 1h","callback_data":"report|v2|a=mute\u0026i=<report>"},{"text":"⚠️ Warn","callback_data":"report|v2|a=warn\u0026i=<report>"}],[{"text":"⚠ Kick","callback_data":"report|v2|a=kick\u0026i=<report>"},{"text":"⛔️ Ban","callback_data":"report|v2|a=ban\u0026i=<report>"}],[{"text":"❎ Delete Message","callback_data":"report|v2|a=delete\u0026i=<report>"},{"text":"📜 History","callback_data":"report|v2|a=history\u0026i=<report>"}],[{"text":"✔️ Mark Resolved","callback_data":"report|v2|a=resolved\u0026i=<report>"}]]},"reply_parameters":{"message_id":505,"allow_sending_without_reply":true},"text":"\u003cb\u003e⚠️ Report:\u003c/b\u003e\n\u003cb\u003e • Report by:\u003c/b\u003e \u003ca href=\"tg://user?id=<reporter>\"\u003eUma\u003c/a\u003e\n\u003cb\u003e • Reported user:\u003c/b\u003e \u003ca href=\"tg://user?id=<member>\"\u003eMal\u0026lt;b\u0026gt;\u003c/a\u003e\n\u003cb\u003eStatus:\u003c/b\u003e \u003ci\u003ePending…\u003c/i\u003e\u003ca href=\"tg://user?id=<admin>\"\u003e` + "\u2063" + `\u003c/a\u003e"}`

func TestReportDeleteRemovesTheAlbum(t *testing.T) {
	e := newReportEnv(t)
	for _, id := range []int64{505, 506} {
		modAlbumAdd(e.chat.Id, "album", id, e.member.Id)
	}
	e.report(t, e.users[0], 505)
	e.act(t, e.admin, reportActDelete)
	calls := e.raw.callsFor("deleteMessages")
	if len(calls) != 1 || !strings.Contains(fmt.Sprint(calls[0].Params["message_ids"]), "505 506") {
		t.Errorf("deleteMessages = %v, want both items of the album", calls)
	}
}

// TestReportHistoryFitsAnAlert holds History to Telegram's 200 characters in every language.
func TestReportHistoryFitsAnAlert(t *testing.T) {
	withRealLocales(t)
	for _, code := range []string{"en", "es", "fr", "hi", "id", "pt", "ru", "uk"} {
		text := settingsText(i18n.MustNewTranslator(code), "reports_history", i18n.TranslationParams{
			"warns": 99999, "mutes": 99999, "kicks": 99999, "bans": 99999,
		})
		if text == "" || utf16Units(text) > 200 || strings.Contains(text, "{") {
			t.Errorf("%s: history = %q (%d units)", code, text, utf16Units(text))
		}
	}
}
