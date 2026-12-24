//go:build testtools

package modules

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/approvals"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

func (e *correctEnv) approved(t *testing.T) *models.ApprovedUsers {
	t.Helper()
	t.Cleanup(func() { _ = approvals.RemoveAllApprovedUsers(e.chat.Id) })
	for _, row := range approvals.GetApprovedUsers(e.chat.Id) {
		if row.UserID == e.member.Id {
			return row
		}
	}
	return nil
}

// TestSpamTrust: once an admin said Not spam, they can also trust the member, which is /approve: every
// filter then leaves them alone, and the answer says so.
func TestSpamTrust(t *testing.T) {
	e := newCorrectEnv(t)
	rec, post := e.deletion(t, 0)
	trust := spamData(spamTrust, rec.ID)
	if got := e.press(t, e.admin, e.logChat(), post.Params["reply_markup"], trust); got != "This is not available." || e.approved(t) != nil {
		t.Fatalf("before Not spam: answer = %q, approved = %+v", got, e.approved(t))
	}
	e.press(t, e.admin, e.logChat(), post.Params["reply_markup"], spamData(spamNotSpam, rec.ID))
	want := []string{"Repost|" + spamData(spamRepost, rec.ID), "Trust this member|" + trust}
	if got := e.lastEdit(t); !slices.Equal(got, want) {
		t.Fatalf("buttons = %q, want %q", got, want)
	}
	edits := e.botSite.client.callsFor("editMessageReplyMarkup")
	keyboard := edits[len(edits)-1].Params["reply_markup"]

	// A member without the right changes nothing.
	if got := e.press(t, e.member, e.logChat(), keyboard, trust); got == "" || e.approved(t) != nil {
		t.Fatalf("a member: answer = %q, approved = %+v", got, e.approved(t))
	}
	// Any admin who may restrict can, and only that button goes.
	got := e.press(t, e.other, e.logChat(), keyboard, trust)
	if !strings.HasPrefix(got, "Trusted.") || !strings.Contains(got, "/unapprove") {
		t.Fatalf("answer = %q", got)
	}
	if row := e.approved(t); row == nil || row.ApprovedBy != e.other.Id {
		t.Fatalf("approved = %+v, want by the presser", row)
	}
	if got := e.lastEdit(t); !slices.Equal(got, want[:1]) {
		t.Fatalf("buttons = %q, want Repost alone", got)
	}
	if got := e.press(t, e.admin, e.logChat(), keyboard, trust); got != "This member is already trusted." {
		t.Fatalf("second press = %q", got)
	}
	if got := trustPosts(e); len(got) != 1 || !strings.Contains(got[0], fmt.Sprintf("[<code>%d</code>]", e.other.Id)) {
		t.Fatalf("approval posts after two presses = %q, want the presser's one", got)
	}
	// Repost leaves Trust in place.
	e.press(t, e.admin, e.logChat(), keyboard, spamData(spamRepost, rec.ID))
	if got := e.lastEdit(t); !slices.Equal(got, want[1:]) {
		t.Fatalf("buttons = %q, want Trust alone", got)
	}
	// The filter leaves the member alone from now on.
	asked, deleted := e.asked.Load(), len(e.callsTo("deleteMessage", e.chat.Id))
	e.post(t, gotgbot.Message{Text: "another text that the AI would call spam"}, false)
	if e.asked.Load() != asked || len(e.callsTo("deleteMessage", e.chat.Id)) != deleted {
		t.Fatal("a trusted member's message was still checked")
	}
}

// trustPosts are the log channel's approval posts.
func trustPosts(e *correctEnv) []string {
	var out []string
	for _, c := range e.callsTo("sendMessage", e.channel) {
		if text := fmt.Sprint(c.Params["text"]); strings.HasPrefix(text, "✅ #APPROVED\n") {
			out = append(out, text)
		}
	}
	return out
}

// TestSpamTrustAnonymous: an anonymous admin's account is not stored as the one who approved.
func TestSpamTrustAnonymous(t *testing.T) {
	e := newCorrectEnv(t)
	rec, post := e.deletion(t, 0)
	e.press(t, e.admin, e.logChat(), post.Params["reply_markup"], spamData(spamNotSpam, rec.ID))
	e.client.mu.Lock()
	e.client.members[fmt.Sprint(e.admin.Id)] = strings.Replace(lockdownAdminJSON(e.admin.Id, true, false), `"is_anonymous":false`, `"is_anonymous":true`, 1)
	e.client.mu.Unlock()
	e.press(t, e.admin, e.logChat(), nil, spamData(spamTrust, rec.ID))
	if row := e.approved(t); row == nil || row.ApprovedBy != lockdownGroupAnonymousBot {
		t.Fatalf("approved = %+v, want by the anonymous admin", row)
	}
	if got := trustPosts(e); len(got) != 1 || strings.Contains(got[0], strconv.FormatInt(e.admin.Id, 10)) {
		t.Fatalf("approval posts = %q, want one that does not name the anonymous admin", got)
	}
}

// TestSpamTrustNotOffered: a decision that the filter was right, a text called fine that was never deleted
// and a channel offer no Trust, and a forged press trusts nobody.
func TestSpamTrustNotOffered(t *testing.T) {
	e := newReviewEnv(t)
	refused := func(name string, id int64) {
		t.Helper()
		if got := e.press(t, e.admin, e.logChat(), nil, spamData(spamTrust, id)); got != "This is not available." || e.approved(t) != nil {
			t.Errorf("%s: answer = %q, approved = %+v", name, got, e.approved(t))
		}
	}
	rec, post := e.deletion(t, 0)
	e.press(t, e.admin, e.logChat(), post.Params["reply_markup"], spamData(spamBan, rec.ID))
	refused("a ban", rec.ID)

	e.judge(0.7, "scam")
	e.post(t, gotgbot.Message{Text: "a doubtful text with https://example.com in it"}, false)
	doubts := e.doubts(t)
	if len(doubts) != 1 {
		t.Fatalf("doubts = %+v", doubts)
	}
	posts := e.callsTo("sendMessage", e.channel)
	e.press(t, e.admin, e.logChat(), posts[len(posts)-1].Params["reply_markup"], spamData(spamNotSpam, doubts[0].ID))
	if got := e.lastEdit(t); len(got) != 0 {
		t.Errorf("a doubtful text called fine: buttons = %q, want none", got)
	}
	refused("a doubt", doubts[0].ID)

	e.judge(0.95, "scam")
	practiceMode(t, e.chat.Id)
	practice := func(text, what string) int64 {
		t.Helper()
		e.post(t, gotgbot.Message{Text: text}, false)
		rows, posts := practiceRows(t, e.chat.Id), e.callsTo("sendMessage", e.channel)
		id := rows[len(rows)-1].ID
		e.press(t, e.admin, e.logChat(), posts[len(posts)-1].Params["reply_markup"], spamData(what, id))
		return id
	}
	refused("Right", practice("practice text that the AI calls spam", spamRight))
	id := practice("another practice text that the AI calls spam", spamNotSpam)
	if got := e.lastEdit(t); len(got) != 1 || got[0] != "Trust this member|"+spamData(spamTrust, id) {
		t.Errorf("a practice hit that was not spam: buttons = %q, want Trust alone", got)
	}
	if err := db.DB.Model(&models.ChatModRecord{}).Where("id = ?", id).Update("target_is_chat", true).Error; err != nil {
		t.Fatal(err)
	}
	refused("a channel", id)
}

// TestSpamTrustAnswerFits holds the alert to Telegram's 200 characters in every language.
func TestSpamTrustAnswerFits(t *testing.T) {
	withRealLocales(t)
	for _, code := range []string{"uk", "en", "es", "fr", "hi", "id", "pt", "ru"} {
		tr := i18n.MustNewTranslator(code)
		for _, key := range []string{"spam_btn_trust", "spam_trusted", "spam_already_trusted", "spam_try_again"} {
			if text := settingsText(tr, key); text == "" || utf16Units(text) > 200 {
				t.Errorf("%s: %s = %q (%d)", code, key, text, utf16Units(text))
			}
		}
	}
}
