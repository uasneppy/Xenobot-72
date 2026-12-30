//go:build testtools

package modules

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/message"
	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/newcomers"
	"github.com/uasneppy/Xenobot-72/xenobot/db/spammarks"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

// reviewEnv is the corrections environment with a provider whose verdict a test sets.
type reviewEnv struct {
	*correctEnv
	verdict atomic.Pointer[string]
}

func newReviewEnv(t *testing.T) *reviewEnv {
	t.Helper()
	e := &reviewEnv{correctEnv: newCorrectEnv(t)}
	e.judge(0.95, "scam")
	withAISpamJevServer(t, func(w http.ResponseWriter, _ *http.Request) {
		e.asked.Add(1)
		_, _ = fmt.Fprint(w, *e.verdict.Load())
	})
	return e
}

// judge sets what the provider answers from now on, for an English message.
func (e *reviewEnv) judge(probability float64, category string) {
	body := aispamDecisionBody(probability, category)
	e.verdict.Store(&body)
}

// logTexts are the posts in the group's log channel.
func (e *reviewEnv) logTexts() (out []string) {
	for _, call := range e.callsTo("sendMessage", e.channel) {
		out = append(out, fmt.Sprint(call.Params["text"]))
	}
	return out
}

func TestAISpamVerdictWords(t *testing.T) {
	for _, tc := range []struct {
		probability, bar float64
		want             string
	}{
		{0.79, 0.80, modrecords.CertaintyUnsure}, {0.80, 0.80, modrecords.CertaintySure},
		{0.96, 0.80, modrecords.CertaintySure}, {0.97, 0.80, modrecords.CertaintyVery},
		{0.97, 0.98, modrecords.CertaintyUnsure}, {1, 0.99, modrecords.CertaintyVery},
	} {
		if got := aispamCertainty(tc.probability, tc.bar); got != tc.want {
			t.Errorf("certainty of %v at a bar of %v = %q, want %q", tc.probability, tc.bar, got, tc.want)
		}
	}
	for choice, want := range map[string]string{
		"promotion": "promotion", "scam": "scam", "link_spam": "link_spam", "repetition": "repetition",
		"none": "", "": "", "something new": "",
	} {
		if got := aispamCategoryOf(choice); got != want {
			t.Errorf("category %q = %q, want %q", choice, got, want)
		}
	}

	withRealLocales(t)
	for _, code := range []string{"uk", "en", "es", "fr", "hi", "id", "pt", "ru"} {
		tr := i18n.MustNewTranslator(code)
		seen := map[string]bool{}
		for _, category := range []string{"", "promotion", "scam", "link_spam", "repetition", "picture"} {
			for _, certainty := range []string{modrecords.CertaintyUnsure, modrecords.CertaintySure, modrecords.CertaintyVery} {
				words := aispamVerdictWords(tr, category, certainty)
				if words == "" || strings.ContainsAny(words, "{}0123456789<&") || seen[words] {
					t.Errorf("%s: %q/%q reads %q", code, category, certainty, words)
				}
				seen[words] = true
			}
		}
		if got := aispamVerdictWords(tr, "scam", ""); got != "" {
			t.Errorf("%s: no certainty reads %q, want nothing", code, got)
		}
	}
}

// TestAISpamVerdictKept: the kind of spam and how sure the filter was are stored and shown in the log post,
// in words and never as a number, for a deletion and for a practice alike.
func TestAISpamVerdictKept(t *testing.T) {
	e := newReviewEnv(t)
	step := func(name string, probability float64, category, line, wantCategory, wantCertainty string) {
		t.Helper()
		e.judge(probability, category)
		e.post(t, gotgbot.Message{Text: "write me now for the easy job, " + name}, false)
		rows, posts := practiceRows(t, e.chat.Id), e.logTexts()
		row, post := rows[len(rows)-1], posts[len(posts)-1]
		if row.AICategory != wantCategory || row.AICertainty != wantCertainty {
			t.Errorf("%s: stored %q, %q, want %q, %q", name, row.AICategory, row.AICertainty, wantCategory, wantCertainty)
		}
		if !slices.Contains(strings.Split(post, "\n"), line) || strings.Contains(post, "0.9") {
			t.Errorf("%s: post = %q, want the line %q and no number", name, post, line)
		}
	}
	step("one", 0.98, "scam", "<b>• AI verdict:</b> scam, very sure", "scam", "very")
	step("two", 0.93, "promotion", "<b>• AI verdict:</b> advertising, sure", "promotion", "sure")
	step("three", 0.99, "none", "<b>• AI verdict:</b> spam, very sure", "", "very")
	practiceMode(t, e.chat.Id)
	step("four", 0.90, "link_spam", "<b>• AI verdict:</b> link spam, sure", "link_spam", "sure")

	// A text an admin marked was judged by no model.
	e.markBad(t, "a text that was marked by an admin before")
	e.post(t, gotgbot.Message{Text: "a text that was marked by an admin before"}, false)
	rows, posts := practiceRows(t, e.chat.Id), e.logTexts()
	if row := rows[len(rows)-1]; row.Source != modrecords.SourceSpamMark || row.AICategory+row.AICertainty != "" {
		t.Errorf("marked text: record = %+v, want no verdict", row)
	}
	if post := posts[len(posts)-1]; strings.Contains(post, "AI verdict") {
		t.Errorf("marked text: post = %q", post)
	}
}

// makeAdmin has Telegram answer that the user administers the group.
func (e *correctEnv) makeAdmin(t *testing.T, user gotgbot.User) {
	t.Helper()
	e.client.mu.Lock()
	e.client.members[fmt.Sprint(user.Id)] = lockdownAdminJSON(user.Id, true, false)
	e.client.mu.Unlock()
	e.botSite.client.responses["getChatAdministrators"] = []byte(`[` + lockdownAdminJSON(user.Id, true, false) + `]`)
	cache.InvalidateAdminCache(e.chat.Id)
	t.Cleanup(func() { cache.InvalidateAdminCache(e.chat.Id) })
}

const doubtTitle = "Not sure, left in the group"

// doubts are the chat's records of messages the filter was not sure about.
func (e *reviewEnv) doubts(t *testing.T) (out []models.ChatModRecord) {
	t.Helper()
	for _, row := range practiceRows(t, e.chat.Id) {
		if row.Source == modrecords.SourceAIDoubt {
			out = append(out, row)
		}
	}
	return out
}

// joined has the member join the group age ago, as the raid counters note it.
func (e *reviewEnv) joined(t *testing.T, user gotgbot.User, age time.Duration) {
	t.Helper()
	if _, err := e.redis.ZAdd(raidKey(e.chat.Id, raidPartJoined), float64(raidNow().Add(-age).UnixMilli()), fmt.Sprint(user.Id)); err != nil {
		t.Fatal(err)
	}
}

// TestAISpamDoubt: a verdict from 0.60 up to the bar about a risky message or a newcomer's is kept with its
// text and asked about in the log channel, and the message stays. It is no deletion: not in the history,
// not in /why, no notice, no item of the raid counter.
func TestAISpamDoubt(t *testing.T) {
	for _, mode := range []aispam.Mode{aispam.ModeOn, aispam.ModePractice} {
		t.Run(fmt.Sprint(mode), func(t *testing.T) {
			e := newReviewEnv(t)
			e.mode(t, mode)
			e.turnOn(t)
			e.judge(0.79, "promotion")
			text := "see the offer on t.me/offers when you have time"
			id := e.post(t, gotgbot.Message{Text: text}, false)

			e.wantNothingDone(t)
			rows, posts := e.doubts(t), e.callsTo("sendMessage", e.channel)
			if len(rows) != 1 || len(posts) != 1 {
				t.Fatalf("records = %+v, posts = %d, want one of each", rows, len(posts))
			}
			row, post := rows[0], fmt.Sprint(posts[0].Params["text"])
			if !row.Practice || row.ActorKind != modrecords.ActorAI || row.MessageID != id ||
				row.AICategory != "promotion" || row.AICertainty != modrecords.CertaintyUnsure {
				t.Errorf("record = %+v", row)
			}
			if ev := evidenceOfRecord(t, row.ID); ev.Text != text || ev.Fingerprint == "" || time.Until(ev.ExpiresAt) > 7*24*time.Hour {
				t.Errorf("evidence = %+v", ev)
			}
			for _, want := range []string{"#AI_NOT_SURE\n<b>" + doubtTitle + "</b>", "<b>• AI verdict:</b> advertising, not sure", "<code>" + text + "</code>"} {
				if !strings.Contains(post, want) {
					t.Errorf("post = %q, lacks %q", post, want)
				}
			}
			want := []string{"Spam|" + spamData(spamRight, row.ID), "Fine|" + spamData(spamNotSpam, row.ID)}
			if got := buttonsOf(posts[0].Params["reply_markup"]); !slices.Equal(got, want) {
				t.Errorf("buttons = %q, want %q", got, want)
			}

			if listed := e.records(t); len(listed) != 0 {
				t.Errorf("the history lists it: %+v", listed)
			}
			if answer, err := whyRead(context.Background(), e.member.Id); err != nil || len(answer.rows) != 0 {
				t.Errorf("/why lists it: %+v, %v", answer.rows, err)
			}
			if e.redis.Exists(raidKey(e.chat.Id, raidPartAIVerdicts)) {
				t.Error("it counts toward the raid protection")
			}
			if counts, err := modrecords.CountAISpam(context.Background(), e.chat.Id, time.Time{}); err != nil || counts.Found != 0 {
				t.Errorf("the week counts it: %+v, %v", counts, err)
			}

			// One item is asked about once, however often it is edited.
			e.post(t, gotgbot.Message{MessageId: id, Text: text + ", or tomorrow"}, true)
			if got := len(e.doubts(t)); got != 1 {
				t.Errorf("records after an edit = %d, want 1", got)
			}
		})
	}
}

// TestAISpamDoubtOnlyWhereAsked: an ordinary message of a member the group knows, a verdict under 0.60, a
// group with nowhere to post and a bot without Redis are left alone.
func TestAISpamDoubtOnlyWhereAsked(t *testing.T) {
	defer raidPosts.wait()
	e := newReviewEnv(t)
	n := 0
	step := func(name string, asked bool, msg gotgbot.Message) {
		t.Helper()
		before := len(e.doubts(t))
		n++
		msg.Text += fmt.Sprintf(" number %d", n)
		e.post(t, msg, false)
		if got := len(e.doubts(t)) - before; got != map[bool]int{true: 1}[asked] {
			t.Errorf("%s: %d records, want asked %v", name, got, asked)
		}
	}
	plain, risky := gotgbot.Message{Text: "good morning everyone, how are you"}, gotgbot.Message{Text: "look at t.me/somewhere please"}

	e.judge(0.75, "scam")
	step("an ordinary message", false, plain)
	step("a link", true, risky)
	forwarded := plain
	forwarded.ForwardOrigin = gotgbot.MessageOriginHiddenUser{SenderUserName: "someone"}
	step("a forward", true, forwarded)

	fresh := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Fresh"}
	e.joined(t, fresh, 23*time.Hour)
	mine := plain
	mine.From = &fresh
	step("a member who joined today", true, mine)
	settled := gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Settled"}
	e.joined(t, settled, 25*time.Hour)
	mine.From = &settled
	step("a member who joined the day before", false, mine)
	mreqSwap(t, &newcomerStateLookup, func(context.Context, int64, int64) (bool, bool, error) { return true, false, nil })
	step("a member the newcomer rules do not ask about", false, mine)
	if _, err := newcomers.Set(context.Background(), e.chat.Id, 1, func(s *newcomers.Settings) { s.NoMedia = true }); err != nil {
		t.Fatal(err)
	}
	step("a member still new by the Newcomers page", true, mine)

	e.judge(0.59, "scam")
	step("a verdict under the lowest bar", false, risky)
	e.judge(0.60, "scam")
	step("a verdict at the lowest bar", true, risky)
	body := aispamDecisionBodyLanguage(0.89, "scam", "other")
	e.verdict.Store(&body)
	step("a verdict under the higher bar of another language", true, risky)

	if err := logchannels.SetCategory(e.chat.Id, logchannels.CategoryAutomated, false); err != nil {
		t.Fatal(err)
	}
	step("nowhere to post", false, risky)
	if err := logchannels.SetCategory(e.chat.Id, logchannels.CategoryAutomated, true); err != nil {
		t.Fatal(err)
	}
	mreqSwap(t, &modRedisClient, func() *redis.Client { return nil })
	step("no Redis to count with", false, risky)
}

// TestAISpamDoubtDailyCap: ten a day of the group's own clock, and a day's cap does not hold a deletion back.
func TestAISpamDoubtDailyCap(t *testing.T) {
	defer raidPosts.wait()
	e := newReviewEnv(t)
	advance := movableClock(t)
	e.judge(0.7, "scam")
	post := func(n int) {
		for i := range n {
			e.post(t, gotgbot.Message{Text: fmt.Sprintf("look at t.me/somewhere number %d of %d", i, len(practiceRows(t, e.chat.Id)))}, false)
		}
	}
	post(aispamDoubtsPerDay + 3)
	if got := len(e.doubts(t)); got != aispamDoubtsPerDay {
		t.Fatalf("records = %d, want %d in one day", got, aispamDoubtsPerDay)
	}
	e.judge(0.95, "scam")
	post(1)
	if got := len(e.records(t)); got != 1 {
		t.Errorf("deletions = %d, want 1", got)
	}
	e.judge(0.7, "scam")
	advance(24 * time.Hour)
	post(1)
	if got := len(e.doubts(t)); got != aispamDoubtsPerDay+1 {
		t.Errorf("records = %d, want one more on the next day", got)
	}
}

// doubt has the member post a message the filter is not sure about and returns its record and log post.
func (e *reviewEnv) doubt(t *testing.T, msg gotgbot.Message) (models.ChatModRecord, moduleBotCall) {
	t.Helper()
	e.judge(0.7, "scam")
	e.post(t, msg, false)
	rows, posts := e.doubts(t), e.callsTo("sendMessage", e.channel)
	if len(rows) == 0 || len(posts) == 0 {
		t.Fatalf("records = %d, posts = %d", len(rows), len(posts))
	}
	return rows[len(rows)-1], posts[len(posts)-1]
}

// TestAISpamDoubtSpam: Spam marks the text, deletes the message and records the deletion as the admin's; a
// message that cannot be deleted still leaves the mark, and the answer says so.
func TestAISpamDoubtSpam(t *testing.T) {
	e := newReviewEnv(t)
	text := "look at t.me/somewhere for the prices"
	row, post := e.doubt(t, gotgbot.Message{Text: text})
	answer := e.press(t, e.admin, e.logChat(), post.Params["reply_markup"], spamData(spamRight, row.ID))
	if answer != "Marked as spam. The message is gone from the group." {
		t.Errorf("answer = %q", answer)
	}
	if !e.wasDeleted(row.MessageID) || verdictOf(t, e.chat.Id, text) != spammarks.VerdictBad {
		t.Errorf("deleted %v, mark %q", e.wasDeleted(row.MessageID), verdictOf(t, e.chat.Id, text))
	}
	if got := e.lastEdit(t); len(got) != 0 {
		t.Errorf("buttons = %q, want none", got)
	}
	rows := e.records(t)
	if len(rows) != 1 || rows[0].ActorKind != modrecords.ActorAdmin || rows[0].ActorID != e.admin.Id ||
		rows[0].Action != modrecords.ActionDelete || rows[0].MessageID != row.MessageID {
		t.Errorf("history = %+v, want the admin's deletion", rows)
	}
	stored, err := modrecords.Get(context.Background(), row.ID)
	if err != nil || stored.CorrectedBy != e.admin.Id || stored.Overturned {
		t.Errorf("record = %+v, %v, want it decided and not wrong", stored, err)
	}
	if e.redis.Exists(raidKey(e.chat.Id, raidPartAIVerdicts)) {
		t.Error("the decision counts toward the raid protection")
	}
	if got := e.press(t, e.other, e.logChat(), nil, spamData(spamNotSpam, row.ID)); got != "Ada already decided this." {
		t.Errorf("the second admin reads %q", got)
	}

	row, post = e.doubt(t, gotgbot.Message{Text: "look at t.me/elsewhere for the prices"})
	e.failMethod("deleteMessage", &gotgbot.TelegramError{Method: "deleteMessage", Code: 400, Description: "Bad Request: message can't be deleted"})
	answer = e.press(t, e.admin, e.logChat(), post.Params["reply_markup"], spamData(spamRight, row.ID))
	if answer != "Marked as spam. I could not delete the message, please delete it yourself." {
		t.Errorf("answer = %q", answer)
	}
	if verdictOf(t, e.chat.Id, "look at t.me/elsewhere for the prices") != spammarks.VerdictBad || len(e.records(t)) != 1 {
		t.Errorf("the mark is lost, or a deletion that did not happen is recorded: %+v", e.records(t))
	}
	e.failMethod("deleteMessage", nil)

	// Nobody deletes an administrator's message through the bot.
	row, post = e.doubt(t, gotgbot.Message{Text: "look at t.me/thirdplace for the prices"})
	e.makeAdmin(t, e.member)
	if got := e.press(t, e.admin, e.logChat(), post.Params["reply_markup"], spamData(spamRight, row.ID)); got != "This is not available." || e.wasDeleted(row.MessageID) {
		t.Errorf("answer = %q, deleted %v", got, e.wasDeleted(row.MessageID))
	}
}

// TestAISpamDoubtOfAMovedGroup: a group that became a supergroup numbers its messages anew, so Spam on a doubt
// from before deletes nothing and says so.
func TestAISpamDoubtOfAMovedGroup(t *testing.T) {
	e := newReviewEnv(t)
	text := "look at t.me/somewhere for the prices"
	row, _ := e.doubt(t, gotgbot.Message{Text: text})
	moved := uniqueModuleChatID()
	t.Cleanup(func() {
		for _, model := range []any{&models.ChatModRecord{}, &models.ChatModEvidence{}, &models.ChatSpamMark{}} {
			db.DB.Where("chat_id = ?", moved).Delete(model)
		}
	})
	rekeyModRecords(e.chat.Id, moved)
	private := gotgbot.Chat{Id: e.admin.Id, Type: "private"}
	if got := e.press(t, e.admin, private, nil, spamData(spamRight, row.ID)); got != "Marked as spam. I could not delete the message, please delete it yourself." {
		t.Errorf("answer = %q", got)
	}
	for _, method := range []string{"deleteMessage", "deleteMessages"} {
		if calls := e.botSite.client.callsFor(method); len(calls) != 0 {
			t.Errorf("%s = %+v, want no message of the new group touched", method, calls)
		}
	}
	if verdictOf(t, moved, text) != spammarks.VerdictBad {
		t.Error("the text is not marked in the new group")
	}
}

// TestAISpamDoubtAlbum: Spam takes the whole album, also long after the album's own short life.
func TestAISpamDoubtAlbum(t *testing.T) {
	e := newReviewEnv(t)
	e.dispatcher.AddHandlerToGroup(handlers.NewMessage(message.All, lockdownModule.albumCollector), raidFloodGroup)
	photo := []gotgbot.PhotoSize{{FileId: "f", FileUniqueId: "u", Width: 1, Height: 1}}
	first := e.post(t, gotgbot.Message{Photo: photo, MediaGroupId: "doubt"}, false)
	row, post := e.doubt(t, gotgbot.Message{Photo: photo, MediaGroupId: "doubt", Caption: "look at t.me/somewhere for the prices"})
	e.redis.FastForward(6 * time.Hour)
	e.press(t, e.admin, e.logChat(), post.Params["reply_markup"], spamData(spamRight, row.ID))
	calls := e.callsTo("deleteMessages", e.chat.Id)
	if len(calls) != 1 || !strings.Contains(fmt.Sprint(calls[0].Params["message_ids"]), fmt.Sprint(first)) {
		t.Errorf("album deletions = %+v, want one with message %d", calls, first)
	}
}

// TestAISpamDoubtFine: Fine marks the text good, so it is judged no more, and leaves the message; there is
// nothing to repost and nobody to trust.
func TestAISpamDoubtFine(t *testing.T) {
	e := newReviewEnv(t)
	text := "look at t.me/somewhere for the prices"
	row, post := e.doubt(t, gotgbot.Message{Text: text})
	if got := e.press(t, e.admin, e.logChat(), post.Params["reply_markup"], spamData(spamNotSpam, row.ID)); got != "Marked as not spam." {
		t.Errorf("answer = %q", got)
	}
	if e.wasDeleted(row.MessageID) || verdictOf(t, e.chat.Id, text) != spammarks.VerdictGood || len(e.lastEdit(t)) != 0 {
		t.Errorf("deleted %v, mark %q, buttons %q", e.wasDeleted(row.MessageID), verdictOf(t, e.chat.Id, text), e.lastEdit(t))
	}
	if stored, err := modrecords.Get(context.Background(), row.ID); err != nil || !stored.Overturned {
		t.Errorf("record = %+v, %v", stored, err)
	}
	asked := e.asked.Load()
	e.post(t, gotgbot.Message{Text: text}, false)
	if e.asked.Load() != asked || len(e.doubts(t)) != 1 {
		t.Error("the same text was asked about again")
	}
}

// TestSpamNothingWasDeleted: where the filter left the message, no answer says that it deletes it again.
func TestSpamNothingWasDeleted(t *testing.T) {
	const want = "Marked as not spam. I cannot remember this text: it is too short, was not shown whole or is no longer kept."
	for _, tc := range []struct {
		name        string
		mode        aispam.Mode
		probability float64
	}{{"Fine on a doubtful message", aispam.ModeOn, 0.7}, {"Not spam in practice", aispam.ModePractice, 0.95}} {
		t.Run(tc.name, func(t *testing.T) {
			e := newReviewEnv(t)
			e.mode(t, tc.mode)
			e.judge(tc.probability, "scam")
			e.post(t, gotgbot.Message{Text: "job t.me/x"}, false)
			rows := practiceRows(t, e.chat.Id)
			if len(rows) != 1 {
				t.Fatalf("records = %+v, want one", rows)
			}
			if got := e.press(t, e.admin, e.logChat(), nil, spamData(spamNotSpam, rows[0].ID)); got != want {
				t.Errorf("answer = %q, want %q", got, want)
			}
		})
	}
}

// Every answer about a message left in the group fits Telegram's 200 characters in every language.
func TestAISpamDoubtAnswersFit(t *testing.T) {
	defer raidPosts.wait()
	withRealLocales(t)
	for _, code := range []string{"uk", "en", "es", "fr", "hi", "id", "pt", "ru"} {
		tr := i18n.MustNewTranslator(code)
		for _, mark := range []string{"spam_confirmed", "spam_doubt_not_remembered", "spam_unknown"} {
			for _, message := range []string{"spam_doubt_gone", "spam_doubt_not_deleted"} {
				answer := settingsText(tr, mark) + " " + settingsText(tr, message)
				if n := utf16Units(answer); n > 200 || settingsText(tr, mark) == "" || settingsText(tr, message) == "" {
					t.Errorf("%s: %s and %s are %d characters: %q", code, mark, message, n, answer)
				}
			}
		}
		if n := utf16Units(settingsText(tr, "spam_marked") + " " + settingsText(tr, "spam_doubt_not_remembered")); n > 200 {
			t.Errorf("%s: the answer to Fine on a text that cannot be remembered is %d characters", code, n)
		}
	}
}

// TestAISpamDoubtNotice: /aispam says that the text of doubtful messages is kept while the filter can ask
// about them, and so does the settings page, which else says what to link.
func TestAISpamDoubtNotice(t *testing.T) {
	const notice = "kept for 7 days too"
	withRealLocales(t)
	tr := i18n.MustNewTranslator("en")
	for _, tc := range []struct {
		mode aispam.Mode
		log  bool
		want bool
	}{{aispam.ModeOn, true, true}, {aispam.ModePractice, true, true}, {aispam.ModeOn, false, false}, {aispam.ModeOff, true, false}} {
		withAISpamConfigured(t)
		if got := strings.Contains(aispamStatusText(tr, tc.mode, false, tc.log, false), notice); got != tc.want {
			t.Errorf("mode %v, log channel %v: said %v, want %v", tc.mode, tc.log, got, tc.want)
		}
	}
	if screen := renderSettingsAISpam(settingsView{Tr: tr}, settingsASState{}, ""); !strings.Contains(screen.Text, notice) {
		t.Errorf("page = %q", screen.Text)
	}
	if screen := renderSettingsAISpam(settingsView{Tr: tr}, settingsASState{NoLog: true}, ""); strings.Contains(screen.Text, notice) ||
		!strings.Contains(screen.Text, "Link a log channel") {
		t.Errorf("page of a group with nowhere to ask = %q", screen.Text)
	}
}
