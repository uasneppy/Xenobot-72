//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

var historyLanguages = []string{"uk", "en", "es", "fr", "hi", "id", "pt", "ru"}

// historyEnv is a lockdown environment (real locales, one administrator) with the History module.
type historyEnv struct {
	*lockdownEnv
	target gotgbot.User
}

// refusingClient answers every sendMessage to one chat with a 403.
type refusingClient struct {
	gotgbot.BotClient
	chatID int64
}

func (r refusingClient) RequestWithContext(ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts) (json.RawMessage, error) {
	if method == "sendMessage" && fmt.Sprint(params["chat_id"]) == strconv.FormatInt(r.chatID, 10) {
		return nil, &gotgbot.TelegramError{Method: method, Code: 403, Description: "Forbidden: bot can't initiate conversation with a user"}
	}
	return r.BotClient.RequestWithContext(ctx, token, method, params, opts)
}

func newHistoryEnv(t *testing.T) *historyEnv {
	t.Helper()
	env := &historyEnv{lockdownEnv: newRealLocaleLockdownEnv(t), target: gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Tar<b>&get"}}
	LoadHistory(env.dispatcher)
	if err := db.DB.Create(&models.User{UserId: env.target.Id, Name: env.target.FirstName}).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	t.Cleanup(func() {
		db.DB.Where("user_id = ?", env.target.Id).Delete(&models.User{})
		db.DB.Where("chat_id = ?", env.chat.Id).Delete(&models.ChatModRecord{})
		cache.InvalidateAdminCache(env.chat.Id)
	})
	return env
}

func historyAdd(t *testing.T, r modrecords.Record) {
	t.Helper()
	if _, err := modrecords.Add(context.Background(), r); err != nil {
		t.Fatalf("modrecords.Add: %v", err)
	}
}

// seed stores n warns of the target, one minute apart, reasons "r01".. with the newest last.
func (e *historyEnv) seed(t *testing.T, n int) {
	t.Helper()
	for i := 1; i <= n; i++ {
		historyAdd(t, modrecords.Record{
			ChatID: e.chat.Id, TargetID: e.target.Id, ActorKind: modrecords.ActorAdmin, ActorID: e.admin.Id,
			Action: modrecords.ActionWarn, Source: modrecords.SourceCommand, Reason: fmt.Sprintf("r%02d", i),
			CreatedAt: time.Now().Add(time.Duration(i-n) * time.Minute),
		})
	}
}

// privateTo returns the texts sent to a private chat.
func (e *historyEnv) privateTo(id int64) []moduleBotCall {
	var out []moduleBotCall
	for _, call := range e.fake.callsFor("sendMessage") {
		if fmt.Sprint(call.Params["chat_id"]) == strconv.FormatInt(id, 10) {
			out = append(out, call)
		}
	}
	return out
}

// press taps a history button in a chat, as from.
func (e *historyEnv) press(from gotgbot.User, chat gotgbot.Chat, data string) {
	e.t.Helper()
	e.tapProofData(from, chat, 77, data)
}

func (e *historyEnv) edits() []moduleBotCall { return e.fake.callsFor("editMessageText") }

func historyIsText(text, key string) bool {
	for _, code := range historyLanguages {
		if want, _ := i18n.MustNewTranslator(code).GetString(key); want != "" && strings.HasPrefix(text, strings.SplitN(want, "{", 2)[0]) {
			return true
		}
	}
	return false
}

func historyButtons(call moduleBotCall) []gotgbot.InlineKeyboardButton {
	return settingsAllButtons(staffKeyboardOf(call.Params["reply_markup"]))
}

func TestHistoryCommand(t *testing.T) {
	e := newHistoryEnv(t)
	until := time.Now().Add(time.Hour)
	add := func(r modrecords.Record) {
		r.ChatID, r.TargetID = e.chat.Id, e.target.Id
		historyAdd(t, r)
	}
	add(modrecords.Record{ActorKind: modrecords.ActorStaff, ActorID: 5, Action: modrecords.ActionBan, Source: modrecords.SourceStaff, Reason: "staffreason", CreatedAt: time.Now().Add(-4 * time.Hour)})
	add(modrecords.Record{ActorKind: modrecords.ActorAI, Action: modrecords.ActionDelete, Source: modrecords.SourceAISpam, CreatedAt: time.Now().Add(-3 * time.Hour)})
	add(modrecords.Record{ActorKind: modrecords.ActorRule, Action: modrecords.ActionMute, Source: modrecords.SourceFlood, UntilAt: &until, CreatedAt: time.Now().Add(-2 * time.Hour)})
	add(modrecords.Record{ActorKind: modrecords.ActorAnonAdmin, Action: modrecords.ActionKick, Source: modrecords.SourceCommand, CreatedAt: time.Now().Add(-time.Hour)})
	add(modrecords.Record{ActorKind: modrecords.ActorAdmin, ActorID: e.admin.Id, Action: modrecords.ActionWarn, Source: modrecords.SourceCommand, Reason: "<b>&" + strings.Repeat("x", 200)})

	e.send(e.admin, "/history")
	if got := e.privateTo(e.chat.Id); len(got) != 1 || !historyIsText(fmt.Sprint(got[0].Params["text"]), "history_usage") {
		t.Fatalf("no target replies = %v", got)
	}

	e.send(e.admin, fmt.Sprintf("/history %d", e.target.Id))
	sent := e.privateTo(e.admin.Id)
	if len(sent) != 1 {
		t.Fatalf("private sends = %d, want 1", len(sent))
	}
	text := fmt.Sprint(sent[0].Params["text"])
	for _, want := range []string{
		"Tar&lt;b&gt;&amp;get", strconv.FormatInt(e.target.Id, 10), "staffreason",
		fmt.Sprintf("tg://user?id=%d", e.admin.Id), "&lt;b&gt;&amp;" + strings.Repeat("x", 95) + "…",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("history lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, strings.Repeat("x", 96)) {
		t.Error("reason not cut at 100 runes")
	}
	tr := i18n.MustNewTranslator("uk")
	for _, code := range historyLanguages {
		if title, _ := i18n.MustNewTranslator(code).GetString("modlog_rule_aispam"); strings.Contains(text, title) {
			tr = i18n.MustNewTranslator(code)
		}
	}
	for _, key := range []string{"modlog_rule_aispam", "history_who_staff", "modlog_rule_flood", "eventmsg_admin_anon", "history_action_delete"} {
		if want, _ := tr.GetString(key); !strings.Contains(text, want) {
			t.Errorf("history lacks %s %q:\n%s", key, want, text)
		}
	}
	// Newest first.
	if strings.Index(text, "xxxx") > strings.Index(text, "staffreason") {
		t.Errorf("not newest first:\n%s", text)
	}

	replies := e.privateTo(e.chat.Id)
	last := fmt.Sprint(replies[len(replies)-1].Params["text"])
	if !historyIsText(last, "history_sent") || strings.Contains(last, "staffreason") {
		t.Errorf("group reply = %q", last)
	}

	e.bot.BotClient = refusingClient{BotClient: e.fake, chatID: e.admin.Id}
	e.send(e.admin, fmt.Sprintf("/history %d", e.target.Id))
	replies = e.privateTo(e.chat.Id)
	refused := replies[len(replies)-1]
	buttons := historyButtons(refused)
	if !historyIsText(fmt.Sprint(refused.Params["text"]), "history_start_first") ||
		len(buttons) != 1 || buttons[0].Url != "https://t.me/XenobotTestBot?start=history" {
		t.Errorf("403 reply = %q buttons %+v", refused.Params["text"], buttons)
	}

	// A plain member gets nothing.
	before := len(e.privateTo(e.target.Id))
	e.fake.setMember(e.chat.Id, e.target.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusMember})
	e.send(e.target, fmt.Sprintf("/history %d", e.target.Id))
	if len(e.privateTo(e.target.Id)) != before {
		t.Error("a member got a history")
	}
}

func TestHistoryAnonymousAdmin(t *testing.T) {
	e := newHistoryEnv(t)
	LoadBotUpdates(e.dispatcher)
	e.seed(t, 1)
	data := e.seedAnonCommand(e.chat, 500, fmt.Sprintf("/history %d", e.target.Id))
	e.tapProofData(e.admin, e.chat, 501, data)
	if sent := e.privateTo(e.admin.Id); len(sent) != 0 {
		t.Fatalf("an unlisted tapper got %d", len(sent))
	}
	e.fake.listAdministrator(e.chat.Id, e.admin.Id)
	cache.InvalidateAdminCache(e.chat.Id)
	data = e.seedAnonCommand(e.chat, 502, fmt.Sprintf("/history %d", e.target.Id))
	e.tapProofData(e.admin, e.chat, 503, data)
	sent := e.privateTo(e.admin.Id)
	if len(sent) != 1 || !strings.Contains(fmt.Sprint(sent[0].Params["text"]), "r01") {
		t.Fatalf("tapper sends = %v", sent)
	}
}

func TestHistoryPaging(t *testing.T) {
	e := newHistoryEnv(t)
	e.seed(t, 23)
	private := gotgbot.Chat{Id: e.admin.Id, Type: "private"}

	e.send(e.admin, fmt.Sprintf("/history %d", e.target.Id))
	first := e.privateTo(e.admin.Id)[0]
	text := fmt.Sprint(first.Params["text"])
	if !strings.Contains(text, "r23") || !strings.Contains(text, "r16") || strings.Contains(text, "r15") {
		t.Fatalf("first page:\n%s", text)
	}
	buttons := historyButtons(first)
	if len(buttons) != 1 || len(buttons[0].CallbackData) > 64 {
		t.Fatalf("first page buttons = %+v", buttons)
	}
	older := buttons[0].CallbackData

	e.press(e.admin, private, older)
	edits := e.edits()
	if len(edits) != 1 {
		t.Fatalf("edits = %d", len(edits))
	}
	second := fmt.Sprint(edits[0].Params["text"])
	if !strings.Contains(second, "r15") || !strings.Contains(second, "r08") || strings.Contains(second, "r16") {
		t.Fatalf("second page:\n%s", second)
	}
	pager := historyButtons(edits[0])
	if len(pager) != 2 {
		t.Fatalf("second page buttons = %+v", pager)
	}
	e.press(e.admin, private, pager[0].CallbackData)
	if back := fmt.Sprint(e.edits()[1].Params["text"]); back != text {
		t.Fatalf("newer page differs:\n%s", back)
	}

	refused := func(name string, from gotgbot.User, chat gotgbot.Chat, data string) {
		t.Helper()
		edits, sends := len(e.edits()), len(e.fake.callsFor("sendMessage"))
		answers := len(e.fake.callsFor("answerCallbackQuery"))
		e.press(from, chat, data)
		got := e.fake.callsFor("answerCallbackQuery")
		if len(e.edits()) != edits || len(e.fake.callsFor("sendMessage")) != sends || len(got) != answers+1 {
			t.Fatalf("%s: something was shown", name)
		}
		if !historyIsText(fmt.Sprint(got[len(got)-1].Params["text"]), "history_unavailable") {
			t.Fatalf("%s: answer = %v", name, got[len(got)-1].Params)
		}
	}
	stranger := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Stranger"}
	e.fake.setMember(e.chat.Id, stranger.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusMember})
	refused("non-admin forged", stranger, gotgbot.Chat{Id: stranger.Id, Type: "private"}, older)
	refused("in a group", e.admin, e.chat, older)
	refused("someone else's private chat", e.admin, gotgbot.Chat{Id: stranger.Id, Type: "private"}, older)
	for name, fields := range map[string]map[string]string{
		"extra field": {"c": strconv.FormatInt(e.chat.Id, 10), "t": "5", "o": "0", "x": "1"},
		"bad offset":  {"c": strconv.FormatInt(e.chat.Id, 10), "t": "5", "o": "-1"},
		"padded":      {"c": strconv.FormatInt(e.chat.Id, 10), "t": "05", "o": "0"},
		"private c":   {"c": "5", "t": "5", "o": "0"},
	} {
		refused(name, e.admin, private, encodeCallbackData("hist", fields))
	}
	e.fake.setMember(e.chat.Id, e.admin.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusMember})
	refused("demoted", e.admin, private, older)
}

// historyUser stores a user row for a member whose name or language a test needs.
func historyUser(t *testing.T, id int64, name string) {
	t.Helper()
	if err := db.DB.Create(&models.User{UserId: id, Name: name}).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	t.Cleanup(func() { db.DB.Where("user_id = ?", id).Delete(&models.User{}) })
}

var historyMarker = regexp.MustCompile(`R\d\d#`)

// TestHistoryPagingShowsEveryRecordOnce walks Older to the end and Newer back over long records of
// two admins, one of them with a long name.
func TestHistoryPagingShowsEveryRecordOnce(t *testing.T) {
	e := newHistoryEnv(t)
	historyUser(t, e.admin.Id, strings.Repeat("&", 64))
	const total = 27
	for i := 1; i <= total; i++ {
		actor := e.admin.Id
		if i%3 == 0 {
			actor = 7
		}
		historyAdd(t, modrecords.Record{
			ChatID: e.chat.Id, TargetID: e.target.Id, ActorKind: modrecords.ActorAdmin, ActorID: actor,
			Action: modrecords.ActionWarn, Source: modrecords.SourceCommand,
			Reason: fmt.Sprintf("R%02d#", i) + strings.Repeat("&", 30), CreatedAt: time.Now().Add(time.Duration(i-total) * time.Minute),
		})
	}
	private := gotgbot.Chat{Id: e.admin.Id, Type: "private"}
	e.send(e.admin, fmt.Sprintf("/history %d", e.target.Id))
	page, offset := e.privateTo(e.admin.Id)[0], 0

	walk := func(older bool) map[string]int {
		seen := map[string]int{}
		for range total {
			for _, m := range historyMarker.FindAllString(fmt.Sprint(page.Params["text"]), -1) {
				seen[m]++
			}
			next, data := offset, ""
			for _, b := range historyButtons(page) {
				_, _, o, ok := historyDecode(b.CallbackData)
				if ok && (o > offset) == older {
					next, data = o, b.CallbackData
				}
			}
			if data == "" {
				return seen
			}
			offset = next
			e.press(e.admin, private, data)
			edits := e.edits()
			page = edits[len(edits)-1]
		}
		t.Fatal("the pager never ends")
		return nil
	}
	olderSeen := walk(true)
	newerSeen := walk(false)
	for name, seen := range map[string]map[string]int{"older": olderSeen, "newer": newerSeen} {
		for i := 1; i <= total; i++ {
			if n := seen[fmt.Sprintf("R%02d#", i)]; n != 1 {
				t.Errorf("walking %s shows R%02d %d times", name, i, n)
			}
		}
	}
}

func TestHistoryLanguages(t *testing.T) {
	e := newHistoryEnv(t)
	e.seed(t, 1)
	historyUser(t, e.admin.Id, "Admin")
	if err := db.DB.Create(&models.Chat{ChatId: e.chat.Id, ChatName: "Langs"}).Error; err != nil {
		t.Fatalf("create chat: %v", err)
	}
	t.Cleanup(func() { db.DB.Where("chat_id = ?", e.chat.Id).Delete(&models.Chat{}) })
	if err := lang.ChangeGroupLanguage(e.chat.Id, "en"); err != nil {
		t.Fatal(err)
	}
	if err := lang.ChangeUserLanguage(e.admin.Id, "es"); err != nil {
		t.Fatal(err)
	}
	e.send(e.admin, fmt.Sprintf("/history %d", e.target.Id))
	private := fmt.Sprint(e.privateTo(e.admin.Id)[0].Params["text"])
	if !strings.Contains(private, "Historial de moderación") {
		t.Errorf("private page is not in the reader's language:\n%s", private)
	}
	group := e.privateTo(e.chat.Id)
	if got := fmt.Sprint(group[len(group)-1].Params["text"]); got != "I sent the history to your private chat." {
		t.Errorf("group reply = %q, want the group's language", got)
	}
}

// historyUnits is the length Telegram counts, measured apart from the production code.
func historyUnits(s string) int {
	for strings.Contains(s, "<") {
		from := strings.Index(s, "<")
		s = s[:from] + s[from+strings.Index(s[from:], ">")+1:]
	}
	return len(utf16.Encode([]rune(html.UnescapeString(s))))
}

func TestHistoryTextsFitEveryLocale(t *testing.T) {
	withRealLocales(t)
	worst := strings.Repeat("😀", 500)
	past := time.Now().Add(-time.Hour)
	var rows []modrecords.Record
	for i := range 20 {
		rows = append(rows, modrecords.Record{
			ChatID: -int64(i%7) - 1, ActorKind: modrecords.ActorAdmin, ActorID: 1234567890123,
			Action: modrecords.ActionResetWarns, Source: modrecords.SourceRequirement,
			Reason: worst, UntilAt: &past, CreatedAt: past,
		})
	}
	name := strings.Repeat("😀", 64)
	for _, code := range historyLanguages {
		tr := i18n.MustNewTranslator(code)
		page := historyPage{
			chatID: -9223372036854775807, targetID: 9223372036854775807, group: name, targetName: name,
			counts: map[string]int{"warn": 99999, "unwarn": 99999, "resetwarns": 99999, "mute": 99999, "unmute": 99999, "kick": 99999, "ban": 99999, "unban": 99999, "delete": 99999},
			rows:   rows[:historyPageSize], names: map[int64]string{1234567890123: name}, offset: 100000,
			loc: time.FixedZone("", 12*3600+45*60),
		}
		text, markup := historyRender(tr, page)
		if n, shown := historyUnits(text), strings.Count(text, "• "); n > 3800 || shown != historyPageSize {
			t.Errorf("%s history = %d units, %d records", code, n, shown)
		}
		for _, row := range markup.InlineKeyboard {
			for _, b := range row {
				if b.CallbackData == "" || len(b.CallbackData) > 64 {
					t.Errorf("%s button %+v", code, b)
				}
			}
		}
		why, buttons := whyRender(tr, whyAnswer{rows: rows, titles: map[int64]string{-1: worst}, clocks: map[int64]*time.Location{}, appeals: map[int64]string{-1: "https://example.org/a", -2: "https://example.org/b", -3: "https://example.org/c", -4: "https://example.org/d", -5: "https://example.org/e", -6: "https://example.org/f"}, now: time.Now()})
		if n := historyUnits(why); n > historyMaxUnits {
			t.Errorf("%s why = %d units", code, n)
		}
		if len(buttons.InlineKeyboard) > whyMaxButtons {
			t.Errorf("%s why buttons = %d", code, len(buttons.InlineKeyboard))
		}
	}
}
