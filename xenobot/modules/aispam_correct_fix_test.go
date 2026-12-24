//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/disabling"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modevidence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/spammarks"
)

const notRemembered = "Corrected. I cannot remember this text (too short, not shown whole or no longer kept), so the filter may delete it again."

// deletionOf has the member post msg's text and entities and returns the record and the log post.
func (e *correctEnv) deletionOf(t *testing.T, msg gotgbot.Message) (modrecords.Record, moduleBotCall) {
	t.Helper()
	e.nextID++
	update := aispamMessageUpdate(e.chat, e.member, e.nextID, msg.Text)
	update.Message.Entities = msg.Entities
	aispamProcessRawUpdate(t, e.dispatcher, e.bot, update)
	waitAISpamChecks()
	rows, posts := e.records(t), e.callsTo("sendMessage", e.channel)
	if len(rows) == 0 || rows[0].MessageID != e.nextID || len(posts) == 0 {
		t.Fatalf("no record and post for message %d: %+v", e.nextID, rows)
	}
	return rows[0], posts[len(posts)-1]
}

func hiddenLink(text, url string) gotgbot.Message {
	return gotgbot.Message{Text: text, Entities: []gotgbot.MessageEntity{{Type: "text_link", Offset: 0, Length: 5, Url: url}}}
}

func evidenceOfRecord(t *testing.T, id int64) *modevidence.Evidence {
	t.Helper()
	ev, err := modevidence.Get(context.Background(), id)
	if err != nil || ev == nil {
		t.Fatalf("evidence = %v, %v", ev, err)
	}
	return ev
}

func (e *correctEnv) wantUncorrected(t *testing.T, id int64, want bool) {
	t.Helper()
	rec, err := modrecords.Get(context.Background(), id)
	if err != nil || rec == nil {
		t.Fatalf("record = %v, %v", rec, err)
	}
	if (rec.CorrectedAt == nil) != want {
		t.Fatalf("record %d uncorrected = %t, want %t", id, rec.CorrectedAt == nil, want)
	}
}

// failMethod makes the bot's method fail with err until it is set back to nil.
func (e *correctEnv) failMethod(method string, err error) {
	e.client.mu.Lock()
	defer e.client.mu.Unlock()
	if err == nil {
		delete(e.client.fail, method)
		return
	}
	e.client.fail[method] = err
}

func TestSpamHiddenLinkIsShown(t *testing.T) {
	e := newCorrectEnv(t)
	const text, url = "click here to get the free coins", "https://scam.example/drain?a=1&b=2"
	rec, post := e.deletionOf(t, hiddenLink(text, url))

	body := fmt.Sprint(post.Params["text"])
	// The evidence stands whole above the last line.
	if want := "\n<code>" + text + "\n\n→ https://scam.example/drain?a=1&amp;b=2</code>\n#id"; !strings.Contains(body, want) {
		t.Fatalf("post = %q, want it to hold %q", body, want)
	}
	if ev := evidenceOfRecord(t, rec.ID); ev.Text != text || ev.Links != url || ev.Fingerprint == "" {
		t.Fatalf("evidence = %+v", *ev)
	}
	// Repost sends the text only.
	e.press(t, e.admin, e.logChat(), post.Params["reply_markup"], spamData(spamNotSpam, rec.ID))
	before := len(e.callsTo("sendMessage", e.chat.Id))
	e.press(t, e.admin, e.logChat(), nil, spamData(spamRepost, rec.ID))
	sends := e.callsTo("sendMessage", e.chat.Id)[before:]
	if len(sends) != 1 || strings.Contains(fmt.Sprint(sends[0].Params["text"]), "scam.example") {
		t.Fatalf("repost = %+v, want the text without the link", sends)
	}
}

func TestSpamNotShownWholeIsNotCleared(t *testing.T) {
	e := newCorrectEnv(t)
	manyLinks := hiddenLink("click here to get the free coins", "https://scam.example/0")
	for i := range 40 {
		entity := manyLinks.Entities[0]
		entity.Url = fmt.Sprintf("https://scam.example/%060d", i)
		manyLinks.Entities = append(manyLinks.Entities, entity)
	}
	long := strings.Repeat("buy coins now ", 100)
	for name, msg := range map[string]gotgbot.Message{
		"a long text":           {Text: long},
		"a text too wide":       {Text: strings.Repeat("&", 990)},
		"too many links":        manyLinks,
		"a text under 20 runes": {Text: "buy coins now"},
	} {
		rec, post := e.deletionOf(t, msg)
		if ev := evidenceOfRecord(t, rec.ID); ev.Fingerprint != "" {
			t.Errorf("%s: fingerprint = %q, want none", name, ev.Fingerprint)
		}
		if n := utf16Units(fmt.Sprint(post.Params["text"])); n > 4096 {
			t.Errorf("%s: post is %d units", name, n)
		}
		if got := e.press(t, e.admin, e.logChat(), post.Params["reply_markup"], spamData(spamNotSpam, rec.ID)); got != notRemembered {
			t.Errorf("%s: answer = %q", name, got)
		}
		e.wantUncorrected(t, rec.ID, false)
	}
	if mark := verdictOf(t, e.chat.Id, long); mark != "" {
		t.Errorf("mark = %q, want none", mark)
	}
}

func TestSpamFromHistory(t *testing.T) {
	e := newCorrectEnv(t)
	const text, url = "click here to get the free coins", "https://scam.example/x"
	rec, _ := e.deletionOf(t, hiddenLink(text, url))
	if _, err := modrecords.Add(context.Background(), modrecords.Record{ChatID: e.chat.Id, TargetID: e.member.Id, ActorKind: modrecords.ActorAdmin, ActorID: e.admin.Id, Action: modrecords.ActionWarn, Source: modrecords.SourceCommand}); err != nil {
		t.Fatalf("modrecords.Add: %v", err)
	}
	gone, err := modrecords.Add(context.Background(), modrecords.Record{ChatID: e.chat.Id, TargetID: e.member.Id, ActorKind: modrecords.ActorAI, Action: modrecords.ActionDelete, Source: modrecords.SourceAISpam, CreatedAt: time.Now().Add(-8 * 24 * time.Hour)})
	if err != nil {
		t.Fatalf("modrecords.Add: %v", err)
	}
	e.nextID++
	aispamProcessUpdate(t, e.dispatcher, e.bot, e.chat, e.admin, e.nextID, fmt.Sprintf("/history %d", e.member.Id))
	page := e.callsTo("sendMessage", e.admin.Id)
	if len(page) != 1 {
		t.Fatalf("history pages = %d, want one", len(page))
	}
	keyboard := page[0].Params["reply_markup"]
	buttons := settingsAllButtons(staffKeyboardOf(keyboard))
	view := spamData(spamView, rec.ID)
	if len(buttons) != 2 || buttons[0].CallbackData != view || !strings.HasPrefix(buttons[0].Text, "Not spam · ") {
		t.Fatalf("history buttons = %+v, want one per AI deletion opening its view", buttons)
	}

	private := gotgbot.Chat{Id: e.admin.Id, Type: "private"}
	lastPage := func() (string, []gotgbot.InlineKeyboardButton, any) {
		t.Helper()
		edits := e.botSite.client.callsFor("editMessageText")
		if len(edits) == 0 {
			t.Fatal("no view was shown")
		}
		params := edits[len(edits)-1].Params
		return fmt.Sprint(params["text"]), settingsAllButtons(staffKeyboardOf(params["reply_markup"])), params["reply_markup"]
	}
	if got := e.press(t, e.admin, private, keyboard, view); got != "" {
		t.Fatalf("view answered %q", got)
	}
	body, buttons, shown := lastPage()
	date := recordDate(e.records(t)[1].CreatedAt, chatClock(context.Background(), e.chat.Id))
	if !strings.Contains(body, "<code>"+text+"\n\n→ "+url+"</code>") || !strings.Contains(body, date) {
		t.Fatalf("view = %q, want the text, the link and the date %s", body, date)
	}
	back := encodeCallbackData(histCallbackNamespace, map[string]string{"c": fmt.Sprint(e.chat.Id), "t": fmt.Sprint(e.member.Id), "o": "0"})
	if len(buttons) != 2 || buttons[0].CallbackData != spamData(spamNotSpam, rec.ID) || buttons[1].CallbackData != back {
		t.Fatalf("view buttons = %+v, want Not spam and Back", buttons)
	}
	// Opening the view corrects nothing.
	e.wantUncorrected(t, rec.ID, true)
	if got := e.press(t, e.admin, private, shown, spamData(spamNotSpam, rec.ID)); got != "Marked as not spam." {
		t.Fatalf("answer = %q", got)
	}
	if got := e.lastEdit(t); len(got) != 3 || got[0] != "Repost|"+spamData(spamRepost, rec.ID) ||
		got[1] != "Trust this member|"+spamData(spamTrust, rec.ID) || !strings.HasSuffix(got[2], "|"+back) {
		t.Fatalf("buttons = %q, want Repost, Trust and Back", got)
	}

	// Past 7 days the view says the text is gone and offers the correction of the record only.
	e.press(t, e.admin, private, keyboard, spamData(spamView, gone))
	body, buttons, _ = lastPage()
	if !strings.Contains(body, "no longer kept") || strings.Contains(body, "<code>"+text) || len(buttons) != 2 {
		t.Fatalf("expired view = %q, %+v", body, buttons)
	}

	// The view takes every check of a press.
	views := len(e.botSite.client.callsFor("editMessageText"))
	noRight := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Ned"}
	e.client.mu.Lock()
	e.client.members[fmt.Sprint(noRight.Id)] = lockdownAdminJSON(noRight.Id, false, true)
	e.client.mu.Unlock()
	e.press(t, noRight, gotgbot.Chat{Id: noRight.Id, Type: "private"}, keyboard, view)
	e.press(t, e.admin, e.logChat(), keyboard, view)
	if len(e.botSite.client.callsFor("editMessageText")) != views {
		t.Fatal("a view was shown to a press that must be refused")
	}
}

func TestSpamFailedEffectGivesTheCorrectionBack(t *testing.T) {
	e := newCorrectEnv(t)
	rec, post := e.deletion(t, 0)
	keyboard := post.Params["reply_markup"]
	edits := func() int { return len(e.botSite.client.callsFor("editMessageReplyMarkup")) }

	e.failMethod("banChatMember", &gotgbot.TelegramError{Code: 400, Description: "Bad Request: not enough rights"})
	if got := e.press(t, e.admin, e.logChat(), keyboard, spamData(spamBan, rec.ID)); got != "I could not ban this member. Try again, or use /ban in the group." {
		t.Fatalf("answer = %q", got)
	}
	e.wantUncorrected(t, rec.ID, true)
	if edits() != 0 || len(e.records(t)) != 1 {
		t.Fatal("a refused ban changed the buttons or was recorded")
	}
	e.failMethod("banChatMember", nil)

	mreqSwap(t, &spamMarkSet, func(context.Context, int64, string, string, int64) error {
		return fmt.Errorf("database refused: %w", spammarks.ErrNotStored)
	})
	if got := e.press(t, e.admin, e.logChat(), keyboard, spamData(spamNotSpam, rec.ID)); got != "I could not remember this text, so nothing was changed. Try again." {
		t.Fatalf("answer = %q", got)
	}
	e.wantUncorrected(t, rec.ID, true)
	if edits() != 0 {
		t.Fatal("a failed mark changed the buttons")
	}
	// The other admin can now decide.
	mreqSwap(t, &spamMarkSet, spammarks.Set)
	if got := e.press(t, e.other, e.logChat(), keyboard, spamData(spamNotSpam, rec.ID)); got != "Marked as not spam." {
		t.Fatalf("answer = %q", got)
	}

	// An outcome nobody knows keeps the correction.
	unknown, unknownPost := e.deletionOf(t, gotgbot.Message{Text: "another long advertisement of coins"})
	e.failMethod("banChatMember", context.DeadlineExceeded)
	if got := e.press(t, e.admin, e.logChat(), unknownPost.Params["reply_markup"], spamData(spamBan, unknown.ID)); got != "I could not confirm the result. Check in the group." {
		t.Fatalf("answer = %q", got)
	}
	e.wantUncorrected(t, unknown.ID, false)

	// A server error may follow a ban that took effect, and so may a failed commit.
	server, serverPost := e.deletionOf(t, gotgbot.Message{Text: "one more long advertisement of coins"})
	e.failMethod("banChatMember", &gotgbot.TelegramError{Code: 502, Description: "Bad Gateway"})
	if got := e.press(t, e.admin, e.logChat(), serverPost.Params["reply_markup"], spamData(spamBan, server.ID)); got != "I could not confirm the result. Check in the group." {
		t.Fatalf("answer to a 502 = %q", got)
	}
	e.wantUncorrected(t, server.ID, false)

	commit, commitPost := e.deletionOf(t, gotgbot.Message{Text: "yet another long advertisement of coins"})
	mreqSwap(t, &spamMarkSet, func(context.Context, int64, string, string, int64) error {
		return fmt.Errorf("commit: connection reset")
	})
	if got := e.press(t, e.admin, e.logChat(), commitPost.Params["reply_markup"], spamData(spamNotSpam, commit.ID)); got != "I could not confirm the result. Check in the group." {
		t.Fatalf("answer to a failed commit = %q", got)
	}
	e.wantUncorrected(t, commit.ID, false)
}

func TestSpamDecidedByAnonymousAdmin(t *testing.T) {
	e := newCorrectEnv(t)
	rec, post := e.deletion(t, 0)
	e.press(t, e.admin, e.logChat(), post.Params["reply_markup"], spamData(spamNotSpam, rec.ID))
	e.client.mu.Lock()
	e.client.members[fmt.Sprint(e.admin.Id)] = strings.Replace(lockdownAdminJSON(e.admin.Id, true, false), `"is_anonymous":false`, `"is_anonymous":true`, 1)
	e.client.mu.Unlock()
	if got := e.press(t, e.other, e.logChat(), nil, spamData(spamBan, rec.ID)); got != "An admin already decided this." {
		t.Fatalf("answer = %q, want the anonymous admin unnamed", got)
	}
}

func TestSpamMarksWhileProviderPaused(t *testing.T) {
	e := newCorrectEnv(t)
	for range aispamBreakerFailures {
		aispamBreakerRecordFailure(e.chat.Id)
	}
	const bad, good = "a known bad advertisement text", "a known good long sentence here"
	for text, verdict := range map[string]string{bad: spammarks.VerdictBad, good: spammarks.VerdictGood} {
		fp := spamFingerprint(moderationViewOf(&gotgbot.Message{Text: text}))
		if err := spammarks.Set(context.Background(), e.chat.Id, fp, verdict, 1); err != nil {
			t.Fatalf("spammarks.Set: %v", err)
		}
	}
	for _, text := range []string{good, "nobody marked this long text at all", bad} {
		e.nextID++
		aispamProcessUpdate(t, e.dispatcher, e.bot, e.chat, e.member, e.nextID, text)
		waitAISpamChecks()
	}
	e.wantDeleted(t, e.nextID)
	if e.asked.Load() != 0 {
		t.Fatalf("asked %d times while paused", e.asked.Load())
	}
}

func TestSpamRepostOutcomes(t *testing.T) {
	e := newCorrectEnv(t)
	offer := func(text string) string {
		rec, post := e.deletionOf(t, gotgbot.Message{Text: text})
		e.press(t, e.admin, e.logChat(), post.Params["reply_markup"], spamData(spamNotSpam, rec.ID))
		return spamData(spamRepost, rec.ID)
	}
	posted := func(text string) (n int) {
		for _, c := range e.callsTo("sendMessage", e.chat.Id) {
			if strings.Contains(fmt.Sprint(c.Params["text"]), text) {
				n++
			}
		}
		return n
	}

	lost := offer("the first cleared advertisement text")
	e.failMethod("sendMessage", context.DeadlineExceeded)
	e.press(t, e.admin, e.logChat(), nil, lost)
	e.failMethod("sendMessage", nil)
	if got := e.press(t, e.admin, e.logChat(), nil, lost); got != "It was already reposted." || posted("the first cleared") != 1 {
		t.Fatalf("after a timeout: answer = %q, sends = %d, want the claim kept", got, posted("the first cleared"))
	}

	twice := offer("the second cleared advertisement text")
	var wg sync.WaitGroup
	for _, from := range []gotgbot.User{e.admin, e.other} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e.tap(t, from, e.logChat(), nil, twice)
		}()
	}
	wg.Wait()
	if n := posted("the second cleared"); n != 1 {
		t.Fatalf("two presses at once posted %d times", n)
	}
}

// A text cut to fit the store is never posted again under the member's name; a cut list of link
// targets does not matter, because only the text is posted.
func TestSpamCutTextIsNotReposted(t *testing.T) {
	e := newCorrectEnv(t)
	manyLinks := hiddenLink("click here to get the free coins", "https://scam.example/0")
	for i := range 40 {
		entity := manyLinks.Entities[0]
		entity.Url = fmt.Sprintf("https://scam.example/%060d", i)
		manyLinks.Entities = append(manyLinks.Entities, entity)
	}
	for name, tc := range map[string]struct {
		msg    gotgbot.Message
		repost bool
	}{
		"a cut text":      {msg: gotgbot.Message{Text: strings.Repeat("buy coins now ", 100)}},
		"cut links alone": {msg: manyLinks, repost: true},
		"a short text":    {msg: gotgbot.Message{Text: "buy coins now"}, repost: true},
	} {
		rec, post := e.deletionOf(t, tc.msg)
		e.press(t, e.admin, e.logChat(), post.Params["reply_markup"], spamData(spamNotSpam, rec.ID))
		want := []string{"Trust this member|" + spamData(spamTrust, rec.ID)}
		if tc.repost {
			want = append([]string{"Repost|" + spamData(spamRepost, rec.ID)}, want...)
		}
		if got := e.lastEdit(t); !slices.Equal(got, want) {
			t.Errorf("%s: buttons = %q, want %q", name, got, want)
		}
		if !tc.repost {
			// A forged press posts nothing either.
			sent := len(e.callsTo("sendMessage", e.chat.Id))
			e.press(t, e.admin, e.logChat(), nil, spamData(spamRepost, rec.ID))
			if n := len(e.callsTo("sendMessage", e.chat.Id)); n != sent {
				t.Errorf("%s: a forged press posted %d messages", name, n-sent)
			}
		}
	}
}

// panicClient panics on one method.
type panicClient struct {
	gotgbot.BotClient
	method string
}

func (c panicClient) RequestWithContext(ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts) (json.RawMessage, error) {
	if method == c.method {
		panic("boom")
	}
	return c.BotClient.RequestWithContext(ctx, token, method, params, opts)
}

func TestSpamPressAnswersOnceAfterPanic(t *testing.T) {
	e := newCorrectEnv(t)
	rec, _ := e.deletion(t, 0)
	mreqSwap[gotgbot.BotClient](t, &e.bot.BotClient, panicClient{BotClient: e.bot.BotClient, method: "getChatMember"})
	if got := e.press(t, e.admin, e.logChat(), nil, spamData(spamNotSpam, rec.ID)); got != "This is not available." {
		t.Fatalf("answer = %q", got)
	}
}

func TestSpamCommandDisabled(t *testing.T) {
	e := newCorrectEnv(t)
	if err := disabling.DisableCMD(e.chat.Id, "spam"); err != nil {
		t.Fatalf("DisableCMD: %v", err)
	}
	t.Cleanup(func() { _ = disabling.EnableCMD(e.chat.Id, "spam") })
	e.nextID++
	update := aispamMessageUpdate(e.chat, e.admin, e.nextID, "/spam")
	update.Message.ReplyToMessage = &gotgbot.Message{MessageId: 3, Chat: e.chat, From: &e.member, Text: "limited offer, write me for the investment"}
	aispamProcessRawUpdate(t, e.dispatcher, e.bot, update)
	if len(e.botSite.client.callsFor("deleteMessage")) != 0 || len(e.records(t)) != 0 {
		t.Fatal("a disabled /spam acted")
	}
}

// A 5xx does not say nothing was posted, so the repost is not given back.
func TestSpamRepostKeptOnServerError(t *testing.T) {
	e := newCorrectEnv(t)
	rec, post := e.deletionOf(t, gotgbot.Message{Text: "an offer the admin liked"})
	e.press(t, e.admin, e.logChat(), post.Params["reply_markup"], spamData(spamNotSpam, rec.ID))
	e.failMethod("sendMessage", &gotgbot.TelegramError{Code: 502, Description: "Bad Gateway"})
	e.press(t, e.admin, e.logChat(), nil, spamData(spamRepost, rec.ID))
	if ev := evidenceOfRecord(t, rec.ID); ev.Repost != modevidence.RepostDone {
		t.Errorf("repost = %q after a 502, want it kept", ev.Repost)
	}
}

// A rate limit means nothing was posted, so the repost can be pressed again.
func TestSpamRepostGivenBackOnRateLimit(t *testing.T) {
	e := newCorrectEnv(t)
	rec, post := e.deletionOf(t, gotgbot.Message{Text: "an offer the admin also liked"})
	e.press(t, e.admin, e.logChat(), post.Params["reply_markup"], spamData(spamNotSpam, rec.ID))
	e.failMethod("sendMessage", &gotgbot.TelegramError{Code: 429, Description: "Too Many Requests: retry after 5"})
	e.press(t, e.admin, e.logChat(), nil, spamData(spamRepost, rec.ID))
	if ev := evidenceOfRecord(t, rec.ID); ev.Repost != modevidence.RepostOffered {
		t.Errorf("repost = %q after a 429, want it offered again", ev.Repost)
	}
}
