//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"
	logrustest "github.com/sirupsen/logrus/hooks/test"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modevidence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/spammarks"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

// correctClient answers getChatMember per user and fails the methods a test names.
type correctClient struct {
	gotgbot.BotClient
	mu      sync.Mutex
	members map[string]string
	fail    map[string]error
}

func (c *correctClient) RequestWithContext(ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts) (json.RawMessage, error) {
	answer, err := c.BotClient.RequestWithContext(ctx, token, method, params, opts)
	c.mu.Lock()
	defer c.mu.Unlock()
	if failed := c.fail[method]; failed != nil {
		return nil, failed
	}
	if method == "getChatMember" {
		if member := c.members[fmt.Sprint(params["user_id"])]; member != "" {
			return json.RawMessage(member), nil
		}
	}
	return answer, err
}

type correctEnv struct {
	*aispamNoticeEnv
	client  *correctClient
	channel int64
	asked   atomic.Int64 // provider calls
	admin   gotgbot.User // may restrict
	other   gotgbot.User // a second admin who may restrict
	member  gotgbot.User // the spammer
}

func memberJSON(user gotgbot.User, status string) string {
	return fmt.Sprintf(`{"status":%q,"is_member":true,"user":{"id":%d,"is_bot":false,"first_name":%q}}`, status, user.Id, user.FirstName)
}

func newCorrectEnv(t *testing.T) *correctEnv {
	t.Helper()
	e := &correctEnv{aispamNoticeEnv: newAISpamNoticeEnv(t), channel: uniqueModuleChatID()}
	withAISpamJevServer(t, func(w http.ResponseWriter, _ *http.Request) {
		e.asked.Add(1)
		_, _ = fmt.Fprint(w, aispamDecisionBody(0.95, "scam"))
	})
	e.admin = gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Ada"}
	e.other = gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Bo"}
	e.member = gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Mal<b>"}
	e.client = &correctClient{BotClient: e.bot.BotClient, fail: map[string]error{}, members: map[string]string{
		fmt.Sprint(e.admin.Id):  lockdownAdminJSON(e.admin.Id, true, false),
		fmt.Sprint(e.other.Id):  lockdownAdminJSON(e.other.Id, true, false),
		fmt.Sprint(e.member.Id): memberJSON(e.member, "member"),
	}}
	e.bot.BotClient = e.client
	LoadHistory(e.dispatcher)
	if err := lang.ChangeGroupLanguage(e.chat.Id, "en"); err != nil {
		t.Fatalf("ChangeGroupLanguage: %v", err)
	}
	for _, id := range []int64{e.admin.Id, e.other.Id} {
		if err := lang.ChangeUserLanguage(id, "en"); err != nil {
			t.Fatalf("ChangeUserLanguage: %v", err)
		}
	}
	for _, user := range []gotgbot.User{e.admin, e.member} {
		if err := db.DB.Model(&models.User{}).Where("user_id = ?", user.Id).Assign(models.User{Name: user.FirstName}).FirstOrCreate(&models.User{UserId: user.Id}).Error; err != nil {
			t.Fatalf("create user: %v", err)
		}
	}
	if err := logchannels.Set(e.chat.Id, e.chat.Title, e.channel); err != nil {
		t.Fatalf("logchannels.Set: %v", err)
	}
	chatID := e.chat.Id
	t.Cleanup(func() {
		db.DB.Where("user_id IN ?", []int64{e.admin.Id, e.other.Id, e.member.Id}).Delete(&models.User{})
		for _, model := range []any{&models.ChatModRecord{}, &models.ChatModEvidence{}, &models.ChatSpamMark{}, &models.LogChannel{}} {
			db.DB.Where("chat_id = ?", chatID).Delete(model)
		}
	})
	return e
}

func (e *correctEnv) callsTo(method string, chatID int64) []moduleBotCall {
	var out []moduleBotCall
	for _, call := range e.botSite.client.callsFor(method) {
		if fmt.Sprint(call.Params["chat_id"]) == strconv.FormatInt(chatID, 10) {
			out = append(out, call)
		}
	}
	return out
}

func (e *correctEnv) records(t *testing.T) []modrecords.Record {
	t.Helper()
	rows, err := modrecords.ListForTarget(context.Background(), e.chat.Id, e.member.Id, 0, 20)
	if err != nil {
		t.Fatalf("ListForTarget: %v", err)
	}
	return rows
}

// deletion has the member post the spam and returns the record of its deletion and the log post.
func (e *correctEnv) deletion(t *testing.T, thread int64) (modrecords.Record, moduleBotCall) {
	t.Helper()
	e.spam(t, e.member, thread)
	rows, posts := e.records(t), e.callsTo("sendMessage", e.channel)
	if len(rows) == 0 || len(posts) == 0 {
		t.Fatalf("records = %d, log posts = %d, want one of each", len(rows), len(posts))
	}
	return rows[0], posts[len(posts)-1]
}

func (e *correctEnv) logChat() gotgbot.Chat { return gotgbot.Chat{Id: e.channel, Type: "channel"} }

// press taps data in chat under a message carrying keyboard and returns the one answer's text.
func (e *correctEnv) press(t *testing.T, from gotgbot.User, chat gotgbot.Chat, keyboard any, data string) string {
	t.Helper()
	before := len(e.botSite.client.callsFor("answerCallbackQuery"))
	e.tap(t, from, chat, keyboard, data)
	answers := e.botSite.client.callsFor("answerCallbackQuery")[before:]
	if len(answers) != 1 {
		t.Fatalf("%q was answered %d times, want once", data, len(answers))
	}
	if text := answers[0].Params["text"]; text != nil {
		return fmt.Sprint(text)
	}
	return ""
}

func (e *correctEnv) tap(t *testing.T, from gotgbot.User, chat gotgbot.Chat, keyboard any, data string) {
	t.Helper()
	message := gotgbot.Message{MessageId: 555, Date: time.Now().Unix(), Chat: chat}
	if buttons := settingsAllButtons(staffKeyboardOf(keyboard)); len(buttons) > 0 {
		markup := gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{buttons}}
		message.ReplyMarkup = &markup
	}
	id := uniqueLinkOwnerID()
	aispamProcessRawUpdate(t, e.dispatcher, e.bot, &gotgbot.Update{UpdateId: id, CallbackQuery: &gotgbot.CallbackQuery{
		Id: fmt.Sprint(id), From: from, Message: message, Data: data, ChatInstance: "correct-test",
	}})
}

// lastEdit is the keyboard of the last button edit, as "text|data" per button.
func (e *correctEnv) lastEdit(t *testing.T) []string {
	t.Helper()
	edits := e.botSite.client.callsFor("editMessageReplyMarkup")
	if len(edits) == 0 {
		t.Fatal("no button was edited")
	}
	return buttonsOf(edits[len(edits)-1].Params["reply_markup"])
}

func buttonsOf(keyboard any) []string {
	out := []string{}
	for _, b := range settingsAllButtons(staffKeyboardOf(keyboard)) {
		out = append(out, b.Text+"|"+b.CallbackData)
	}
	return out
}

func verdictOf(t *testing.T, chatID int64, text string) string {
	t.Helper()
	mark, err := spammarks.Get(context.Background(), chatID, spamFingerprint(moderationViewOf(&gotgbot.Message{Text: text})))
	if err != nil {
		t.Fatalf("spammarks.Get: %v", err)
	}
	return mark
}

func TestSpamFingerprint(t *testing.T) {
	of := func(msg gotgbot.Message) string { return spamFingerprint(moderationViewOf(&msg)) }
	link := func(url string) gotgbot.Message {
		return gotgbot.Message{Text: "claim the free coins here", Entities: []gotgbot.MessageEntity{{Type: "text_link", Offset: 0, Length: 5, Url: url}}}
	}
	base := of(gotgbot.Message{Text: "claim the free coins here"})
	if len(base) != 32 {
		t.Fatalf("fingerprint = %q, want 32 hex characters", base)
	}
	for name, msg := range map[string]gotgbot.Message{
		"a repeat":            {Text: "claim the free coins here"},
		"case and spaces":     {Text: "  CLAIM   the free\ncoins here "},
		"look-alike letters":  {Text: "сlаim thе free coins here"}, // Cyrillic с, а, е
		"the same as caption": {Caption: "claim the free coins here"},
	} {
		if got := of(msg); got != base {
			t.Errorf("%s: fingerprint = %q, want %q", name, got, base)
		}
	}
	links := []string{of(link("https://good.example/a")), of(link("https://evil.example/a")), of(link("https://gооd.example/a"))}
	if links[0] == base || links[0] == links[1] || links[0] == links[2] {
		t.Errorf("link fingerprints = %q, want each link (a look-alike domain too) to be its own text", links)
	}
	if of(gotgbot.Message{Text: "see exаmple.com today ok"}) == of(gotgbot.Message{Text: "see example.com today ok"}) {
		t.Error("a look-alike domain written in the text shares the fingerprint")
	}
	for name, msg := range map[string]gotgbot.Message{
		"short text": {Text: "buy now"}, "picture with no caption": {Photo: []gotgbot.PhotoSize{{FileId: "p"}}},
	} {
		if got := of(msg); got != "" {
			t.Errorf("%s: fingerprint = %q, want none", name, got)
		}
	}
}

func TestSpamMarksDecideWithoutTheProvider(t *testing.T) {
	e := newCorrectEnv(t)
	mark := func(text, verdict string) {
		fp := spamFingerprint(moderationViewOf(&gotgbot.Message{Text: text}))
		if err := spammarks.Set(context.Background(), e.chat.Id, fp, verdict, 1); err != nil {
			t.Fatalf("spammarks.Set: %v", err)
		}
	}
	mark(aispamNoticeSpamText, spammarks.VerdictGood)
	e.spam(t, e.member, 0)
	if e.asked.Load() != 0 || len(e.callsTo("deleteMessage", e.chat.Id)) != 0 {
		t.Fatalf("good mark: asked %d, deleted %d, want the message kept with no call", e.asked.Load(), len(e.callsTo("deleteMessage", e.chat.Id)))
	}

	// The mark speaks for that text only, never for its sender.
	e.nextID++
	aispamProcessUpdate(t, e.dispatcher, e.bot, e.chat, e.member, e.nextID, "another long advertisement t.me/other")
	waitAISpamChecks()
	if e.asked.Load() != 1 || len(e.callsTo("deleteMessage", e.chat.Id)) != 1 {
		t.Fatalf("other text: asked %d, deleted %d, want it judged and deleted", e.asked.Load(), len(e.callsTo("deleteMessage", e.chat.Id)))
	}

	mark(aispamNoticeSpamText, spammarks.VerdictBad)
	rows, posts := len(e.records(t)), len(e.callsTo("sendMessage", e.channel))
	e.spam(t, e.member, 0)
	if e.asked.Load() != 1 || len(e.callsTo("deleteMessage", e.chat.Id)) != 2 {
		t.Fatalf("bad mark: asked %d, deleted %d, want a deletion with no call", e.asked.Load(), len(e.callsTo("deleteMessage", e.chat.Id)))
	}
	if len(e.records(t)) != rows+1 || len(e.callsTo("sendMessage", e.channel)) != posts+1 {
		t.Fatal("a bad mark's deletion is not recorded like an AI deletion")
	}

	mreqSwap(t, &spamMarkGet, func(context.Context, int64, string) (string, error) {
		return spammarks.VerdictGood, fmt.Errorf("database down")
	})
	e.spam(t, e.member, 0)
	if e.asked.Load() != 2 {
		t.Fatalf("unreadable mark: asked %d, want the provider asked", e.asked.Load())
	}
}

func TestSpamEvidenceAndLogPost(t *testing.T) {
	e := newCorrectEnv(t)
	rec, post := e.deletion(t, 77)
	ev, err := modevidence.Get(context.Background(), rec.ID)
	if err != nil || ev == nil {
		t.Fatalf("evidence = %v, %v", ev, err)
	}
	wantFP := spamFingerprint(moderationViewOf(&gotgbot.Message{Text: aispamNoticeSpamText}))
	if ev.Text != aispamNoticeSpamText || ev.ThreadID != 77 || ev.MediaID != "" || ev.Fingerprint != wantFP {
		t.Fatalf("evidence = %+v", *ev)
	}
	if left := time.Until(ev.ExpiresAt); left < 7*24*time.Hour-time.Minute || left > 7*24*time.Hour {
		t.Fatalf("evidence expires in %v, want 7 days", left)
	}
	text := fmt.Sprint(post.Params["text"])
	if !strings.Contains(text, "\n<code>"+aispamNoticeSpamText+"</code>\n#id") {
		t.Fatalf("post = %q, want the text in a code block", text)
	}
	want := []string{"Not spam", "Ban"}
	buttons := settingsAllButtons(staffKeyboardOf(post.Params["reply_markup"]))
	if len(buttons) != 2 || buttons[0].CallbackData != spamData(spamNotSpam, rec.ID) || buttons[1].CallbackData != spamData(spamBan, rec.ID) {
		t.Fatalf("buttons = %+v, want %v of record %d", buttons, want, rec.ID)
	}

	for name, body := range map[string]string{
		"emoji": strings.Repeat("😀", 2100), "tag": "</code><a href=x>tap</a>" + strings.Repeat("&", 1500),
	} {
		cut := modLogWithEvidence("header\n#AUTO_DELETE", body)
		if n := utf16Units(cut); n > 4096 {
			t.Errorf("%s: post is %d units, want at most 4096", name, n)
		}
		block := strings.TrimSuffix(strings.SplitN(cut, "<code>", 2)[1], "</code>")
		if strings.ContainsAny(block, "<>") || strings.Contains(block, "\uFFFD") || !strings.HasSuffix(block, "…") {
			t.Errorf("%s: block %.60q is not escaped, whole and marked as cut", name, block)
		}
	}
}

func TestSpamNotSpamAndRepost(t *testing.T) {
	e := newCorrectEnv(t)
	rec, post := e.deletion(t, 77)
	keyboard := post.Params["reply_markup"]

	if got := e.press(t, e.admin, e.logChat(), keyboard, spamData(spamNotSpam, rec.ID)); got != "Marked as not spam." {
		t.Fatalf("answer = %q", got)
	}
	if rows := e.records(t); rows[0].CorrectedBy != e.admin.Id || rows[0].CorrectedAt == nil {
		t.Fatalf("record not corrected by the presser: %+v", rows[0])
	}
	if mark := verdictOf(t, e.chat.Id, aispamNoticeSpamText); mark != spammarks.VerdictGood {
		t.Fatalf("mark = %q, want good", mark)
	}
	repost := spamData(spamRepost, rec.ID)
	if got := e.lastEdit(t); len(got) != 2 || got[0] != "Repost|"+repost || got[1] != "Trust this member|"+spamData(spamTrust, rec.ID) {
		t.Fatalf("buttons = %q, want Repost and Trust", got)
	}
	// The same text is no longer deleted.
	deleted := len(e.callsTo("deleteMessage", e.chat.Id))
	e.spam(t, e.member, 0)
	if len(e.callsTo("deleteMessage", e.chat.Id)) != deleted {
		t.Fatal("a text called not spam was deleted again")
	}
	// A second admin's Ban loses, and nobody is banned.
	if got := e.press(t, e.other, e.logChat(), keyboard, spamData(spamBan, rec.ID)); got != "Ada already decided this." {
		t.Fatalf("answer = %q, want who decided", got)
	}
	if len(e.botSite.client.callsFor("banChatMember")) != 0 {
		t.Fatal("the losing press banned")
	}

	// A refusal from Telegram gives the repost back.
	e.client.mu.Lock()
	e.client.fail["sendMessage"] = &gotgbot.TelegramError{Code: 400, Description: "Bad Request: TOPIC_CLOSED"}
	e.client.mu.Unlock()
	if got := e.press(t, e.admin, e.logChat(), nil, repost); got != "I could not repost the message." {
		t.Fatalf("answer = %q", got)
	}
	e.client.mu.Lock()
	delete(e.client.fail, "sendMessage")
	e.client.mu.Unlock()

	before := len(e.callsTo("sendMessage", e.chat.Id))
	if got := e.press(t, e.other, e.logChat(), keyboard, repost); got != "Reposted." {
		t.Fatalf("answer = %q", got)
	}
	sends := e.callsTo("sendMessage", e.chat.Id)[before:]
	if len(sends) != 1 || sends[0].Params["text"] != "Mal&lt;b&gt; wrote:\n"+aispamNoticeSpamText || fmt.Sprint(sends[0].Params["message_thread_id"]) != "77" {
		t.Fatalf("repost = %+v", sends)
	}
	if preview, ok := sends[0].Params["link_preview_options"].(*gotgbot.LinkPreviewOptions); !ok || !preview.IsDisabled {
		t.Fatalf("link preview = %+v, want off", sends[0].Params["link_preview_options"])
	}
	if got := e.press(t, e.admin, e.logChat(), keyboard, repost); got != "It was already reposted." {
		t.Fatalf("answer = %q", got)
	}
	if len(e.callsTo("sendMessage", e.chat.Id)) != before+1 {
		t.Fatal("the text was posted twice")
	}
}

func TestSpamBanButton(t *testing.T) {
	e := newCorrectEnv(t)
	rec, post := e.deletion(t, 0)
	// A member who already left is still banned.
	e.client.mu.Lock()
	e.client.members[fmt.Sprint(e.member.Id)] = memberJSON(e.member, "left")
	e.client.mu.Unlock()
	posts := len(e.callsTo("sendMessage", e.channel))

	if got := e.press(t, e.admin, e.logChat(), post.Params["reply_markup"], spamData(spamBan, rec.ID)); got != "Banned." {
		t.Fatalf("answer = %q", got)
	}
	bans := e.botSite.client.callsFor("banChatMember")
	if len(bans) != 1 || fmt.Sprint(bans[0].Params["user_id"]) != fmt.Sprint(e.member.Id) || bans[0].Params["until_date"] != nil {
		t.Fatalf("bans = %+v, want one permanent ban of the member", bans)
	}
	rows := e.records(t)
	if len(rows) != 2 || rows[0].Action != modrecords.ActionBan || rows[0].ActorID != e.admin.Id || rows[1].CorrectedBy != e.admin.Id {
		t.Fatalf("rows = %+v, want the ban by the presser and the deletion corrected", rows)
	}
	if got := e.callsTo("sendMessage", e.channel); len(got) != posts+1 || !strings.Contains(fmt.Sprint(got[posts].Params["text"]), "#BAN") {
		t.Fatalf("log posts = %+v, want one #BAN", got[posts:])
	}
	if got := e.lastEdit(t); len(got) != 0 {
		t.Fatalf("buttons = %q, want none", got)
	}
	// A replay does nothing.
	if got := e.press(t, e.admin, e.logChat(), post.Params["reply_markup"], spamData(spamBan, rec.ID)); got != "Ada already decided this." {
		t.Fatalf("answer = %q", got)
	}
	if len(e.botSite.client.callsFor("banChatMember")) != 1 {
		t.Fatal("the replay banned again")
	}
}

func TestSpamPressRefused(t *testing.T) {
	e := newCorrectEnv(t)
	rec, post := e.deletion(t, 0)
	keyboard := post.Params["reply_markup"]
	const refused = "This is not available."
	stranger := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Eve"}
	noRight := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Ned"}
	e.client.mu.Lock()
	e.client.members[fmt.Sprint(stranger.Id)] = memberJSON(stranger, "member")
	e.client.members[fmt.Sprint(noRight.Id)] = lockdownAdminJSON(noRight.Id, false, true)
	e.client.mu.Unlock()
	for _, id := range []int64{stranger.Id, noRight.Id} {
		if err := lang.ChangeUserLanguage(id, "en"); err != nil {
			t.Fatalf("ChangeUserLanguage: %v", err)
		}
	}
	warn := modrecords.Record{ChatID: e.chat.Id, TargetID: e.member.Id, ActorKind: modrecords.ActorAdmin, ActorID: e.admin.Id, Action: modrecords.ActionWarn, Source: modrecords.SourceCommand}
	warnID, err := modrecords.Add(context.Background(), warn)
	if err != nil {
		t.Fatalf("modrecords.Add: %v", err)
	}
	good := spamData(spamNotSpam, rec.ID)
	private := gotgbot.Chat{Id: e.other.Id, Type: "private"}

	for _, c := range []struct {
		name string
		from gotgbot.User
		chat gotgbot.Chat
		data string
	}{
		{"a member", stranger, e.logChat(), good},
		{"an admin without the restrict right", noRight, e.logChat(), good},
		{"another channel", e.admin, gotgbot.Chat{Id: uniqueModuleChatID(), Type: "channel"}, good},
		{"the group itself", e.admin, e.chat, good},
		{"another person's private chat", e.admin, private, good},
		{"no such record", e.admin, e.logChat(), spamData(spamNotSpam, rec.ID+1000000)},
		{"a record that is no AI deletion", e.admin, e.logChat(), spamData(spamBan, warnID)},
		{"right on a real deletion", e.admin, e.logChat(), spamData(spamRight, rec.ID)},
		{"repost before not spam", e.admin, e.logChat(), spamData(spamRepost, rec.ID)},
		{"unknown action", e.admin, e.logChat(), strings.Replace(good, "a=good", "a=nope", 1)},
		{"a non-canonical ID", e.admin, e.logChat(), strings.Replace(good, "r=", "r=0", 1)},
		{"an extra field", e.admin, e.logChat(), good + "&x=1"},
	} {
		if got := e.press(t, c.from, c.chat, keyboard, c.data); got != refused {
			t.Errorf("%s: answer = %q, want %q", c.name, got, refused)
		}
	}
	// A target /ban refuses is refused before the record is used up.
	e.botSite.client.responses["getChatAdministrators"] = []byte(`[` + lockdownAdminJSON(e.member.Id, true, false) + `]`)
	cache.InvalidateAdminCache(e.chat.Id)
	if got := e.press(t, e.admin, e.logChat(), keyboard, spamData(spamBan, rec.ID)); got != refused {
		t.Errorf("ban of an admin: answer = %q", got)
	}
	// The channel stopped being the group's log channel: its old posts are dead.
	if err := logchannels.Set(e.chat.Id, e.chat.Title, uniqueModuleChatID()); err != nil {
		t.Fatalf("logchannels.Set: %v", err)
	}
	if got := e.press(t, e.admin, e.logChat(), keyboard, good); got != refused {
		t.Errorf("an old log channel: answer = %q", got)
	}
	rows := e.records(t)
	if rows[len(rows)-1].CorrectedAt != nil || verdictOf(t, e.chat.Id, aispamNoticeSpamText) != "" ||
		len(e.botSite.client.callsFor("banChatMember")) != 0 || len(e.botSite.client.callsFor("editMessageReplyMarkup")) != 0 {
		t.Fatal("a refused press changed something")
	}
}

func TestSpamConcurrentPresses(t *testing.T) {
	e := newCorrectEnv(t)
	rec, post := e.deletion(t, 0)
	before := len(e.botSite.client.callsFor("answerCallbackQuery"))
	var wg sync.WaitGroup
	for from, data := range map[gotgbot.User]string{e.admin: spamData(spamNotSpam, rec.ID), e.other: spamData(spamBan, rec.ID)} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e.tap(t, from, e.logChat(), post.Params["reply_markup"], data)
		}()
	}
	wg.Wait()

	var lost int
	answers := e.botSite.client.callsFor("answerCallbackQuery")[before:]
	for _, a := range answers {
		if strings.HasSuffix(fmt.Sprint(a.Params["text"]), "already decided this.") {
			lost++
		}
	}
	banned := len(e.botSite.client.callsFor("banChatMember")) == 1
	marked := verdictOf(t, e.chat.Id, aispamNoticeSpamText) == spammarks.VerdictGood
	if len(answers) != 2 || lost != 1 || banned == marked {
		t.Fatalf("answers = %d, lost = %d, banned = %t, marked = %t, want one winner", len(answers), lost, banned, marked)
	}
}

func TestSpamRightOnPractice(t *testing.T) {
	e := newCorrectEnv(t)
	id, err := modrecords.Add(context.Background(), modrecords.Record{
		ChatID: e.chat.Id, TargetID: e.member.Id, ActorKind: modrecords.ActorAI, Practice: true,
		Action: modrecords.ActionDelete, Source: modrecords.SourceAISpam,
	})
	if err != nil {
		t.Fatalf("modrecords.Add: %v", err)
	}
	fp := spamFingerprint(moderationViewOf(&gotgbot.Message{Text: aispamNoticeSpamText}))
	if err := modevidence.Put(context.Background(), modevidence.Evidence{RecordID: id, ChatID: e.chat.Id, Text: aispamNoticeSpamText, Fingerprint: fp, ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatalf("modevidence.Put: %v", err)
	}
	if got := e.press(t, e.admin, e.logChat(), nil, spamData(spamRight, id)); got != "Marked as spam." {
		t.Fatalf("answer = %q", got)
	}
	if mark := verdictOf(t, e.chat.Id, aispamNoticeSpamText); mark != spammarks.VerdictBad {
		t.Fatalf("mark = %q, want bad", mark)
	}

	// Nothing to remember: the answer must not read as if the admin had cleared the text.
	forgotten, err := modrecords.Add(context.Background(), modrecords.Record{
		ChatID: e.chat.Id, TargetID: e.member.Id, ActorKind: modrecords.ActorAI, Practice: true,
		Action: modrecords.ActionDelete, Source: modrecords.SourceAISpam,
	})
	if err != nil {
		t.Fatalf("modrecords.Add: %v", err)
	}
	const want = "Marked as spam. I cannot remember this text (too short, not shown whole or no longer kept), so it will be judged afresh next time."
	if got := e.press(t, e.admin, e.logChat(), nil, spamData(spamRight, forgotten)); got != want {
		t.Fatalf("answer = %q, want %q", got, want)
	}
}

func TestSpamCommand(t *testing.T) {
	e := newCorrectEnv(t)
	LoadBotUpdates(e.dispatcher)
	const spam = "limited offer, write me for the investment"
	send := func(from gotgbot.User, senderChat *gotgbot.Chat, reply *gotgbot.Message) []string {
		t.Helper()
		before := len(e.callsTo("sendMessage", e.chat.Id))
		e.nextID++
		update := aispamMessageUpdate(e.chat, from, e.nextID, "/spam")
		update.Message.Date = time.Now().Unix()
		update.Message.SenderChat = senderChat
		update.Message.ReplyToMessage = reply
		aispamProcessRawUpdate(t, e.dispatcher, e.bot, update)
		var said []string
		for _, call := range e.callsTo("sendMessage", e.chat.Id)[before:] {
			said = append(said, fmt.Sprint(call.Params["text"]))
		}
		return said
	}
	message := func(from gotgbot.User, id int64) *gotgbot.Message {
		return &gotgbot.Message{MessageId: id, Date: time.Now().Unix(), Chat: e.chat, From: &from, Text: spam}
	}
	stranger := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Eve"}
	e.client.mu.Lock()
	e.client.members[fmt.Sprint(stranger.Id)] = memberJSON(stranger, "member")
	e.client.mu.Unlock()

	for _, c := range []struct {
		name  string
		from  gotgbot.User
		reply *gotgbot.Message
		want  string
	}{
		{"a member asks", stranger, message(e.member, 1), "Only admins"},
		{"no reply", e.admin, nil, "Reply to the spam message with /spam."},
		{"an admin's message", e.admin, message(e.other, 2), "group admins"},
		{"the bot's message", e.admin, message(e.bot.User, 3), "on myself"},
		{"a service account", e.admin, message(gotgbot.User{Id: 777000, FirstName: "Telegram"}, 4), "that sender"},
	} {
		if said := send(c.from, nil, c.reply); len(said) != 1 || !strings.Contains(said[0], c.want) {
			t.Errorf("%s: said %q, want one refusal with %q", c.name, said, c.want)
		}
	}
	if len(e.botSite.client.callsFor("deleteMessage")) != 0 || len(e.records(t)) != 0 || verdictOf(t, e.chat.Id, spam) != "" {
		t.Fatal("a refused /spam changed something")
	}

	if said := send(e.admin, nil, message(e.member, 10)); len(said) != 0 {
		t.Fatalf("/spam said %q in the group, want nothing", said)
	}
	e.wantDeleted(t, 10)
	rows := e.records(t)
	if len(rows) != 1 || rows[0].Action != modrecords.ActionDelete || rows[0].Source != modrecords.SourceAISpam ||
		rows[0].ActorKind != modrecords.ActorAdmin || rows[0].ActorID != e.admin.Id || rows[0].MessageID != 10 {
		t.Fatalf("rows = %+v, want one delete by the admin", rows)
	}
	if mark := verdictOf(t, e.chat.Id, spam); mark != spammarks.VerdictBad {
		t.Fatalf("mark = %q, want bad", mark)
	}
	// The same text is then deleted with no provider call.
	e.nextID++
	aispamProcessUpdate(t, e.dispatcher, e.bot, e.chat, e.member, e.nextID, spam)
	waitAISpamChecks()
	if e.asked.Load() != 0 {
		t.Fatalf("asked %d times about a text marked as spam", e.asked.Load())
	}
	e.wantDeleted(t, 10, e.nextID)

	// An album goes whole.
	for _, id := range []int64{20, 21} {
		modAlbumAdd(e.chat.Id, "g1", id, e.member.Id)
	}
	item := message(e.member, 20)
	item.MediaGroupId = "g1"
	send(e.admin, nil, item)
	if calls := e.botSite.client.callsFor("deleteMessages"); len(calls) != 1 || fmt.Sprint(calls[0].Params["message_ids"]) != "[20 21]" {
		t.Fatalf("album deletes = %+v", calls)
	}

	// A channel posting as itself is deleted too.
	channel := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "channel", Title: "Ads"}
	post := message(gotgbot.User{Id: 136817688, IsBot: true, FirstName: "Channel"}, 30)
	post.SenderChat = &channel
	send(e.admin, nil, post)
	e.wantDeleted(t, 10, e.nextID-2, 30)

	// An anonymous admin proves who they are first; the record never names them.
	e.botSite.client.responses["getChatAdministrators"] = []byte(`[` + lockdownAdminJSON(e.other.Id, true, false) + `]`)
	cache.InvalidateAdminCache(e.chat.Id)
	said := send(gotgbot.User{Id: 1087968824, IsBot: true, FirstName: "Group", Username: "GroupAnonymousBot"}, &e.chat, message(e.member, 40))
	if len(said) != 1 {
		t.Fatalf("anonymous /spam said %q, want the proof prompt", said)
	}
	prompts := e.callsTo("sendMessage", e.chat.Id)
	proof := settingsAllButtons(staffKeyboardOf(prompts[len(prompts)-1].Params["reply_markup"]))
	id := uniqueLinkOwnerID()
	aispamProcessRawUpdate(t, e.dispatcher, e.bot, &gotgbot.Update{UpdateId: id, CallbackQuery: &gotgbot.CallbackQuery{
		Id: "proof", From: e.other, Data: proof[0].CallbackData, ChatInstance: "correct-test",
		Message: gotgbot.Message{MessageId: 9001, Date: time.Now().Unix(), Chat: e.chat},
	}})
	if rows := e.records(t); rows[0].MessageID != 40 || rows[0].ActorKind != modrecords.ActorAnonAdmin || rows[0].ActorID != 0 {
		t.Fatalf("anonymous row = %+v", rows[0])
	}
}

// TestSpamSaysWhatItDidNotRemember: /spam deletes a text it cannot remember all the same, and says once that
// the same text will not be recognised.
func TestSpamSaysWhatItDidNotRemember(t *testing.T) {
	for _, tc := range []struct {
		name, text, want string
		fail             bool
	}{
		{"too short", "casino t.me/x", "I will not recognise it next time: I remember texts of 20 characters or more", false},
		{"not saved", "limited offer, write me for the investment", "I may not recognise it next time", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newCorrectEnv(t)
			if tc.fail {
				mreqSwap(t, &spamMarkSet, func(context.Context, int64, string, string, int64) error { return errors.New("database is down") })
			}
			update := aispamMessageUpdate(e.chat, e.admin, 11, "/spam")
			update.Message.Date = time.Now().Unix()
			update.Message.ReplyToMessage = &gotgbot.Message{MessageId: 10, Date: time.Now().Unix(), Chat: e.chat, From: &e.member, Text: tc.text}
			aispamProcessRawUpdate(t, e.dispatcher, e.bot, update)

			e.wantDeleted(t, 10)
			var marks int64
			if err := db.DB.Model(&models.ChatSpamMark{}).Where("chat_id = ?", e.chat.Id).Count(&marks).Error; err != nil || marks != 0 {
				t.Errorf("marks = %d, %v, want none", marks, err)
			}
			answers := e.callsTo("sendMessage", e.chat.Id)
			if len(answers) != 1 || !strings.Contains(fmt.Sprint(answers[0].Params["text"]), tc.want) {
				t.Errorf("/spam said %+v, want once %q", answers, tc.want)
			}
		})
	}
}

func TestSpamLogsCarryIDsOnly(t *testing.T) {
	e := newCorrectEnv(t)
	hook := logrustest.NewGlobal()
	level := log.GetLevel()
	log.SetLevel(log.DebugLevel)
	t.Cleanup(func() { log.SetLevel(level); hook.Reset() })

	const text, name = "SENTINELTEXT buy my coins today t.me/sentinellink", "SENTINELNAME"
	member := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: name}
	e.nextID++
	aispamProcessUpdate(t, e.dispatcher, e.bot, e.chat, member, e.nextID, text)
	waitAISpamChecks()
	rows, err := modrecords.ListForTarget(context.Background(), e.chat.Id, member.Id, 0, 1)
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows = %v, %v", rows, err)
	}
	e.press(t, e.admin, e.logChat(), nil, spamData(spamNotSpam, rows[0].ID))
	refused := &gotgbot.TelegramError{Code: 400, Description: "Bad Request: refused"}
	e.client.mu.Lock()
	for _, method := range []string{"sendMessage", "deleteMessage", "editMessageReplyMarkup", "answerCallbackQuery"} {
		e.client.fail[method] = refused
	}
	e.client.mu.Unlock()
	e.tap(t, e.admin, e.logChat(), nil, spamData(spamRepost, rows[0].ID))
	e.nextID++
	update := aispamMessageUpdate(e.chat, e.admin, e.nextID, "/spam")
	update.Message.ReplyToMessage = &gotgbot.Message{MessageId: 3, Chat: e.chat, From: &member, Text: text}
	aispamProcessRawUpdate(t, e.dispatcher, e.bot, update)

	entries := hook.AllEntries()
	if len(entries) == 0 {
		t.Fatal("nothing was logged, so the test proves nothing")
	}
	for _, entry := range entries {
		line, err := entry.String()
		if err != nil {
			t.Fatalf("entry: %v", err)
		}
		if strings.Contains(strings.ToLower(line), "sentinel") {
			t.Errorf("a log line carries member text or a name: %s", line)
		}
	}
}
