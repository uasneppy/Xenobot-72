//go:build testtools

package modules

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/approvals"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modevidence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/spammarks"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// asReviewEnv is the settings environment with a member whose messages the filter decided about.
type asReviewEnv struct {
	*settingsEnv
	owner, member gotgbot.User
	at            time.Time
}

func newASReviewEnv(t *testing.T) *asReviewEnv {
	t.Helper()
	env := newSettingsASEnv(t)
	e := &asReviewEnv{
		settingsEnv: env, owner: env.newOwner(env.chat),
		member: gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Mal<b>"},
		at:     time.Now().Add(-time.Hour).Truncate(time.Second),
	}
	if err := db.DB.Create(&models.User{UserId: e.member.Id, Name: e.member.FirstName}).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.DB.Where("user_id = ?", e.member.Id).Delete(&models.User{})
		_ = approvals.RemoveAllApprovedUsers(env.chat.Id)
		for _, model := range []any{&models.ChatModRecord{}, &models.ChatModEvidence{}, &models.ChatSpamMark{}} {
			db.DB.Where("chat_id = ?", env.chat.Id).Delete(model)
		}
	})
	return e
}

// decision stores one decision of the filter, a minute after the one before, with the text it was about; no
// text is one that is no longer kept.
func (e *asReviewEnv) decision(t *testing.T, r modrecords.Record, text string) int64 {
	t.Helper()
	e.at = e.at.Add(time.Minute)
	r.ChatID, r.TargetID, r.Action, r.MessageID = e.chat.Id, e.member.Id, modrecords.ActionDelete, e.at.Unix()
	if r.ActorKind == "" {
		r.ActorKind = modrecords.ActorAI
	}
	id, err := modrecords.Add(context.Background(), r)
	if err != nil {
		t.Fatalf("modrecords.Add: %v", err)
	}
	if err := db.DB.Model(&models.ChatModRecord{}).Where("id = ?", id).Update("created_at", e.at.UTC()).Error; err != nil {
		t.Fatal(err)
	}
	if text == "" {
		return id
	}
	if err := modevidence.Put(context.Background(), modevidence.Evidence{
		RecordID: id, ChatID: e.chat.Id, Text: text, ExpiresAt: time.Now().Add(time.Hour),
		Fingerprint: spamFingerprint(moderationViewOf(&gotgbot.Message{Text: text})),
	}); err != nil {
		t.Fatalf("modevidence.Put: %v", err)
	}
	return id
}

func (e *asReviewEnv) aiDeletion(t *testing.T, text string) int64 {
	t.Helper()
	return e.decision(t, modrecords.Record{
		Source: modrecords.SourceAISpam, Category: modrecords.CategoryScam, Certainty: modrecords.CertaintyVery,
	}, text)
}

// tap presses the button of the last drawn screen whose label starts with label.
func (e *asReviewEnv) tap(t *testing.T, label string) (string, []gotgbot.InlineKeyboardButton) {
	t.Helper()
	_, keyboard := e.lastEdit(e.owner.Id, settingsASMsgID)
	for _, button := range settingsAllButtons(keyboard) {
		if strings.HasPrefix(button.Text, label) {
			e.pressRaw(settingsPrivateChat(e.owner), e.owner, settingsASMsgID, button.CallbackData)
			text, keyboard := e.lastEdit(e.owner.Id, settingsASMsgID)
			return text, settingsAllButtons(keyboard)
		}
	}
	t.Fatalf("no button %q in %+v", label, keyboard)
	return "", nil
}

func asLabels(buttons []gotgbot.InlineKeyboardButton) (out []string) {
	for _, button := range buttons {
		out = append(out, button.Text)
	}
	return out
}

// TestAISpamDecisionWordsOfADoubt: a doubtful message is "left in the group" only until an admin calls it spam, which
// deletes it.
func TestAISpamDecisionWordsOfADoubt(t *testing.T) {
	withRealLocales(t)
	tr, now := i18n.MustNewTranslator("en"), time.Now()
	left := settingsText(tr, "spam_state_left")
	for _, tc := range []struct {
		name string
		rec  modrecords.Record
		left bool
	}{
		{"nobody answered", modrecords.Record{}, true},
		{"an admin said it is fine", modrecords.Record{CorrectedAt: &now, Overturned: true}, true},
		{"an admin said spam", modrecords.Record{CorrectedAt: &now}, false},
	} {
		tc.rec.Source, tc.rec.Practice = modrecords.SourceAIDoubt, true
		tc.rec.Category, tc.rec.Certainty = modrecords.CategoryScam, modrecords.CertaintyUnsure
		got := aispamDecisionWords(tr, tc.rec)
		if strings.Contains(got, left) != tc.left || !strings.Contains(got, settingsText(tr, "spam_kind_scam")) {
			t.Errorf("%s: %q, want %q in it = %v", tc.name, got, left, tc.left)
		}
	}
}

// TestSettingsAISpamReview: the page's button opens the newest decisions, five a page, with who, when, what
// the filter did and thought, the start of the text and what an admin answered; a number opens the message
// with its buttons, and Back returns to its page.
func TestSettingsAISpamReview(t *testing.T) {
	e := newASReviewEnv(t)
	ctx := context.Background()
	// Not decisions of the filter: an admin's /spam, a rule, and another group's.
	e.decision(t, modrecords.Record{Source: modrecords.SourceAISpam, ActorKind: modrecords.ActorAdmin, ActorID: 5}, "by hand")
	e.decision(t, modrecords.Record{Source: modrecords.SourceBlacklist, ActorKind: modrecords.ActorRule}, "a blocked word")

	oldest := e.aiDeletion(t, "the oldest <b>text</b> of them all, long enough to be marked")
	wrong := e.aiDeletion(t, "the text that was called not spam")
	if _, _, err := modrecords.Correct(ctx, wrong, e.owner.Id, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := modrecords.Overturn(ctx, wrong); err != nil {
		t.Fatal(err)
	}
	right := e.aiDeletion(t, "the text that was called spam")
	if _, _, err := modrecords.Correct(ctx, right, e.owner.Id, time.Now()); err != nil {
		t.Fatal(err)
	}
	e.aiDeletion(t, "")
	e.decision(t, modrecords.Record{Source: modrecords.SourceSpamMark, ActorKind: modrecords.ActorRule}, "a text an admin had marked")
	e.decision(t, modrecords.Record{Source: modrecords.SourceAISpam, Practice: true,
		Category: modrecords.CategoryPromotion, Certainty: modrecords.CertaintySure}, "a practice text")
	e.decision(t, modrecords.Record{Source: modrecords.SourceAIDoubt, Practice: true,
		Category: modrecords.CategoryLinkSpam, Certainty: modrecords.CertaintyUnsure}, "a doubtful text "+strings.Repeat("ю", 200))

	settingsASPress(e.settingsEnv, e.owner, "a", settingsActOpen, "p", settingsPageAISpam)
	text, buttons := e.tap(t, staffMarker("settings_btn_as_review"))
	if !strings.Contains(text, staffMarker("settings_page_as_review")) {
		t.Fatalf("list = %q", text)
	}
	entries := strings.Split(text, "\n\n")[1:]
	if len(entries) != 6 {
		t.Fatalf("%d parts, want five decisions and the hint: %q", len(entries), entries)
	}
	name := formattedName(e.member)
	for i, want := range [][]string{
		{"<b>1.</b> ", name, "spam_state_left", "spam_kind_link_spam", "spam_sure_not", "a doubtful text", "spam_admin_open"},
		{"<b>2.</b> ", name, "spam_state_practice", "spam_kind_promotion", "spam_sure", "a practice text", "spam_admin_open"},
		{"<b>3.</b> ", name, "spam_state_deleted", "modlog_rule_spammark", "a text an admin had marked", "spam_admin_open"},
		{"<b>4.</b> ", name, "spam_state_deleted", "spam_kind_scam", "spam_sure_very", "spam_text_gone", "spam_admin_open"},
		{"<b>5.</b> ", name, "spam_state_deleted", "the text that was called spam", "spam_admin_spam"},
	} {
		for _, part := range want {
			if strings.Contains(part, "_") {
				part = staffMarker(part)
			}
			if !strings.Contains(entries[i], part) {
				t.Errorf("entry %d = %q, want %q in it", i+1, entries[i], part)
			}
		}
	}
	if strings.Contains(entries[0], strings.Repeat("ю", 100)) || !strings.Contains(entries[0], "…") {
		t.Errorf("entry 1 = %q, want the start of the text alone", entries[0])
	}
	if got := asLabels(buttons); len(got) != 8 || !slices.Equal(got[:5], []string{"🔎 1", "🔎 2", "🔎 3", "🔎 4", "🔎 5"}) ||
		!strings.HasPrefix(got[5], staffMarker("staff_panel_next")) {
		t.Fatalf("buttons = %q", got)
	}

	// The second page numbers on.
	text, buttons = e.tap(t, staffMarker("staff_panel_next"))
	if !strings.Contains(text, "<b>7.</b> ") || !strings.Contains(text, staffMarker("spam_admin_good")) ||
		!strings.Contains(text, "the oldest &lt;b&gt;text&lt;/b&gt; of them all") || strings.Contains(text, "by hand") || strings.Contains(text, "a blocked word") {
		t.Errorf("second page = %q", text)
	}
	if got := asLabels(buttons); len(got) != 5 || got[0] != "🔎 6" || got[1] != "🔎 7" || !strings.HasPrefix(got[2], staffMarker("staff_panel_prev")) {
		t.Fatalf("buttons = %q", got)
	}

	// A number opens the message; a deletion can be called right here.
	text, buttons = e.tap(t, "🔎 7")
	if !strings.Contains(text, "<code>the oldest &lt;b&gt;text&lt;/b&gt; of them all") || !strings.Contains(text, staffMarker("spam_sure_very")) {
		t.Errorf("message = %q", text)
	}
	want := []string{staffMarker("spam_btn_right"), staffMarker("spam_btn_not_spam"), staffMarker("spam_btn_ban"), staffMarker("settings_btn_back")}
	if got := asLabels(buttons); !slices.Equal(got, want) {
		t.Fatalf("buttons = %q, want %q", got, want)
	}
	e.pressRaw(settingsPrivateChat(e.owner), e.owner, settingsASMsgID, buttons[0].CallbackData)
	if answer, _ := e.lastAnswer(); !strings.Contains(answer, staffMarker("spam_confirmed")) {
		t.Errorf("Right answered %q", answer)
	}
	if mark := verdictOf(t, e.chat.Id, "the oldest <b>text</b> of them all, long enough to be marked"); mark != spammarks.VerdictBad {
		t.Errorf("mark = %q, want bad", mark)
	}
	if rec, _ := modrecords.Get(ctx, oldest); rec == nil || rec.CorrectedBy != e.owner.Id || rec.Overturned {
		t.Errorf("record = %+v, want right by the owner", rec)
	}
	// Back returns to the page that holds it.
	e.pressRaw(settingsPrivateChat(e.owner), e.owner, settingsASMsgID, buttons[3].CallbackData)
	if text, _ := e.lastEdit(e.owner.Id, settingsASMsgID); !strings.Contains(text, "<b>7.</b> ") || strings.Contains(text, staffMarker("spam_admin_open")) {
		t.Errorf("Back drew %q, want page 2 with every answer", text)
	}

	// A decided one shows the answer and what is left to do.
	text, buttons = e.tap(t, "🔎 6")
	if !strings.Contains(text, staffMarker("spam_admin_good")) {
		t.Errorf("message = %q", text)
	}
	if got := asLabels(buttons); !slices.Equal(got, []string{staffMarker("spam_btn_trust"), staffMarker("settings_btn_back")}) {
		t.Fatalf("buttons = %q, want Trust and Back", got)
	}
	e.tap(t, staffMarker("spam_btn_trust"))
	if !approvals.IsUserApproved(e.chat.Id, e.member.Id) {
		t.Error("Trust approved nobody")
	}
	text, _ = e.tap(t, staffMarker("settings_btn_back"))
	if !strings.Contains(text, "<b>6.</b> ") {
		t.Errorf("Back drew %q", text)
	}
	text, _ = e.tap(t, staffMarker("settings_btn_back"))
	if !strings.Contains(text, staffMarker("settings_as_line_week")) {
		t.Errorf("Back of the list drew %q, want the page", text)
	}
}

func formattedName(user gotgbot.User) string {
	return strings.NewReplacer("<", "&lt;", ">", "&gt;").Replace(user.FirstName)
}

// TestSettingsAISpamReviewOldText: a text kept longer to improve the filter is not shown to the group's admins
// after its 7 days.
func TestSettingsAISpamReviewOldText(t *testing.T) {
	e := newASReviewEnv(t)
	e.at = time.Now().Add(-8 * 24 * time.Hour)
	id := e.aiDeletion(t, "a labelled text of last week")
	if err := db.DB.Model(&models.ChatModEvidence{}).Where("record_id = ?", id).
		Updates(map[string]any{"labelled": true, "label": modevidence.LabelBad, "expires_at": time.Now().Add(24 * time.Hour).UTC()}).Error; err != nil {
		t.Fatal(err)
	}
	settingsASPress(e.settingsEnv, e.owner, "a", settingsActASReview, "v", "1")
	list, _ := e.lastEdit(e.owner.Id, settingsASMsgID)
	message, buttons := e.tap(t, "🔎 1")
	for _, text := range []string{list, message} {
		if strings.Contains(text, "last week") || !strings.Contains(text, staffMarker("spam_text_gone")) {
			t.Errorf("screen = %q, want no text", text)
		}
	}
	if len(buttons) != 4 {
		t.Errorf("buttons = %q, want the record still to be decided", asLabels(buttons))
	}
	// It is still kept for its label, so the words must not say that it is gone.
	withRealLocales(t)
	if got := settingsText(i18n.MustNewTranslator("en"), "spam_text_gone"); got != "The text is no longer shown." {
		t.Errorf("the screen reads %q", got)
	}
}

// TestSettingsAISpamReviewMark: a mark is undone in the list, so a group needs no log channel for it.
func TestSettingsAISpamReviewMark(t *testing.T) {
	e := newASReviewEnv(t)
	const marked = "a text that an admin had marked as spam"
	print := spamFingerprint(moderationViewOf(&gotgbot.Message{Text: marked}))
	if err := spammarks.Set(context.Background(), e.chat.Id, print, spammarks.VerdictBad, e.owner.Id); err != nil {
		t.Fatal(err)
	}
	e.decision(t, modrecords.Record{Source: modrecords.SourceSpamMark, ActorKind: modrecords.ActorRule}, marked)
	settingsASPress(e.settingsEnv, e.owner, "a", settingsActASReview, "v", "1")
	_, buttons := e.tap(t, "🔎 1")
	want := []string{staffMarker("spam_btn_not_spam"), staffMarker("spam_btn_ban"), staffMarker("settings_btn_back")}
	if got := asLabels(buttons); !slices.Equal(got, want) {
		t.Fatalf("buttons = %q, want %q", got, want)
	}
	e.tap(t, staffMarker("spam_btn_not_spam"))
	if mark := verdictOf(t, e.chat.Id, marked); mark == spammarks.VerdictBad {
		t.Error("the mark is still there")
	}
}

// TestSettingsAISpamReviewBan: Ban from the page's list offers the clean-up in the presser's own language, and its
// button there deletes in the group.
func TestSettingsAISpamReviewBan(t *testing.T) {
	e := newASReviewEnv(t)
	withRealLocales(t)
	LoadBans(e.dispatcher)
	if err := errors.Join(lang.ChangeGroupLanguage(e.chat.Id, "uk"), lang.ChangeUserLanguage(e.owner.Id, "en")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB.Where("user_id = ?", e.owner.Id).Delete(&models.User{}) })
	e.aiDeletion(t, "write me for the easy job")
	lastMessagesSeed(t, e.chat.Id, e.member.Id, deletionNow().Add(-time.Minute), 41, 42)
	settingsASPress(e.settingsEnv, e.owner, "a", settingsActASReview, "v", "1")
	e.tap(t, "🔎 1")

	const clean = "Delete their last messages (2)"
	text, keyboard := e.lastEdit(e.owner.Id, settingsASMsgID)
	labels := func() []string { return asLabels(settingsAllButtons(keyboard)) }
	// press taps the button under the view as it stands and returns the answer; the view follows the edit.
	press := func(label, method string) string {
		t.Helper()
		buttons := settingsAllButtons(keyboard)
		at, edits := slices.Index(labels(), label), len(e.fake.callsFor(method))
		if at < 0 {
			t.Fatalf("no button %q in %q", label, labels())
		}
		id := e.updateID()
		if err := e.dispatcher.ProcessUpdate(e.bot, &gotgbot.Update{UpdateId: id, CallbackQuery: &gotgbot.CallbackQuery{
			Id: fmt.Sprint(id), From: e.owner, ChatInstance: "review-ban", Data: buttons[at].CallbackData,
			Message: gotgbot.Message{
				MessageId: settingsASMsgID, Date: 1, Chat: settingsPrivateChat(e.owner), Text: text,
				ReplyMarkup: &gotgbot.InlineKeyboardMarkup{InlineKeyboard: keyboard},
			},
		}}, nil); err != nil {
			t.Fatal(err)
		}
		calls := e.fake.callsFor(method)[edits:]
		if len(calls) != 1 || fmt.Sprint(calls[0].Params["chat_id"]) != fmt.Sprint(e.owner.Id) {
			t.Fatalf("%s: %s = %+v, want one of the private message", label, method, calls)
		}
		keyboard = staffKeyboardOf(calls[0].Params["reply_markup"])
		if edited, ok := calls[0].Params["text"]; ok {
			text = fmt.Sprint(edited)
		}
		answer, _ := e.lastAnswer()
		return answer
	}

	press("Ban", "editMessageReplyMarkup")
	if !slices.Contains(labels(), clean) {
		t.Fatalf("after Ban the buttons are %q, want %q", labels(), clean)
	}
	const done = "Their last messages were deleted: 2."
	if answer := press(clean, "editMessageText"); answer != done {
		t.Errorf("answer = %q", answer)
	}
	deletes := e.fake.callsFor("deleteMessages")
	if len(deletes) != 1 || fmt.Sprint(deletes[0].Params["chat_id"]) != fmt.Sprint(e.chat.Id) ||
		!slices.Equal(bulkDeletes(t, deletes)[0], []int64{41, 42}) {
		t.Fatalf("deleteMessages = %+v, want one of 41 and 42 in the group", deletes)
	}
	if !strings.Contains(text, done) || slices.Contains(labels(), clean) {
		t.Errorf("the view = %q %q", text, labels())
	}
}

// TestSettingsAISpamReviewDoubt: Spam and Fine work from the list too, and a doubt offers no Trust.
func TestSettingsAISpamReviewDoubt(t *testing.T) {
	e := newASReviewEnv(t)
	const doubtful = "a text the filter was not sure about"
	e.decision(t, modrecords.Record{Source: modrecords.SourceAIDoubt, Practice: true, Certainty: modrecords.CertaintyUnsure}, doubtful)
	settingsASPress(e.settingsEnv, e.owner, "a", settingsActASReview, "v", "1")
	_, buttons := e.tap(t, "🔎 1")
	if got := asLabels(buttons); !slices.Equal(got, []string{staffMarker("spam_btn_spam"), staffMarker("spam_btn_fine"), staffMarker("settings_btn_back")}) {
		t.Fatalf("buttons = %q", got)
	}
	e.tap(t, staffMarker("spam_btn_fine"))
	if mark := verdictOf(t, e.chat.Id, doubtful); mark != spammarks.VerdictGood {
		t.Errorf("mark = %q, want good", mark)
	}
	if edits := e.fake.callsFor("editMessageReplyMarkup"); len(edits) != 0 && strings.Contains(fmt.Sprint(edits[len(edits)-1].Params["reply_markup"]), spamTrust) {
		t.Error("a doubt called fine offers Trust")
	}
}

// TestSettingsAISpamReviewRefused: the list and a message in it need the live right to restrict members, a
// private menu and well-formed data.
func TestSettingsAISpamReviewRefused(t *testing.T) {
	e := newASReviewEnv(t)
	id := e.aiDeletion(t, "a secret text of a member")
	leaks := func(name string) {
		t.Helper()
		for _, chatID := range []int64{e.owner.Id, e.admin.Id, e.member.Id, e.chat.Id} {
			for _, method := range []string{"editMessageText", "sendMessage"} {
				for _, call := range e.fake.callsFor(method) {
					if fmt.Sprint(call.Params["chat_id"]) == fmt.Sprint(chatID) && strings.Contains(fmt.Sprint(call.Params["text"]), "a secret text") {
						t.Fatalf("%s showed the text: %v", name, call.Params["text"])
					}
				}
			}
		}
	}
	for _, kv := range [][]string{{}, {"v", "0"}, {"v", "x"}, {"v", "-1"}, {"v", "12345"}, {"v", "1", "t", "a"}} {
		settingsASPress(e.settingsEnv, e.owner, append([]string{"a", settingsActASReview}, kv...)...)
		if answer, alert := e.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("common_callback_invalid_request")) {
			t.Errorf("%v answered %q", kv, answer)
		}
	}
	e.press(e.owner, settingsASMsgID, e.groupFields(e.owner, "a", settingsActASReview, "v", "1"))
	leaks("a group menu")

	// An administrator without the right to restrict sees neither the list nor a message.
	e.fake.setMemberRaw(e.chat.Id, e.admin.Id, lockdownAdminJSON(e.admin.Id, false, true))
	settingsASPress(e.settingsEnv, e.admin, "a", settingsActASReview, "v", "1")
	if answer, alert := e.lastAnswer(); !alert || !strings.Contains(answer, staffMarker("settings_no_restrict")) {
		t.Errorf("no right answered %q", answer)
	}
	e.pressRaw(settingsPrivateChat(e.admin), e.admin, settingsASMsgID, spamData(spamLook, id))
	e.pressRaw(settingsPrivateChat(e.member), e.member, settingsASMsgID, spamData(spamLook, id))
	leaks("a presser without the right")
	// Outside the presser's private chat nobody sees it.
	e.pressRaw(e.chat, e.owner, settingsASMsgID, spamData(spamLook, id))
	leaks("the group")

	// A read that fails opens nothing.
	mreqSwap(t, &settingsASReviewRead, func(context.Context, int64, int) (aispamReview, error) {
		return aispamReview{}, errors.New("db down")
	})
	settingsASPress(e.settingsEnv, e.owner, "a", settingsActASReview, "v", "1")
	if text, _ := e.lastEdit(e.owner.Id, settingsASMsgID); !strings.Contains(text, staffMarker("settings_cannot_open")) {
		t.Errorf("a failed read drew %q", text)
	}
}

// TestSettingsAISpamReviewFitsEveryLocale draws the longest page, the empty one and every kind of entry in
// every language.
func TestSettingsAISpamReviewFitsEveryLocale(t *testing.T) {
	withRealLocales(t)
	sources := []modrecords.Record{
		{Source: modrecords.SourceAISpam}, {Source: modrecords.SourceAISpam, Practice: true},
		{Source: modrecords.SourceSpamMark}, {Source: modrecords.SourceAIDoubt, Practice: true},
	}
	now := time.Now()
	for _, code := range []string{"uk", "en", "es", "fr", "hi", "id", "pt", "ru"} {
		tr := i18n.MustNewTranslator(code)
		view := settingsView{Tr: tr, Private: true, OwnerKey: "c", OwnerValue: "-1001234567890", GroupID: -1001234567890,
			GroupTitle: strings.Repeat("&<ж😀", 16), OpenerName: "N"}
		check := func(label string, screen settingsScreen) {
			t.Helper()
			if n := panelUTF16Len(screen.Text); n > 3800 || strings.Contains(screen.Text, "{") || strings.Contains(screen.Text, "\n\n\n") {
				t.Errorf("%s: %d UTF-16 units, or an unfilled or empty part: %q", label, n, screen.Text)
			}
			if screen.Omitted != 0 || len(screen.Keyboard.InlineKeyboard) > 8 {
				t.Errorf("%s: omitted %d, %d rows", label, screen.Omitted, len(screen.Keyboard.InlineKeyboard))
			}
			for _, button := range settingsAllButtons(screen.Keyboard.InlineKeyboard) {
				if n := utf8.RuneCountInString(button.Text); n == 0 || n > 20 || len(button.CallbackData) == 0 || len(button.CallbackData) > 64 {
					t.Errorf("%s: button %+v", label, button)
				}
			}
		}
		for _, source := range sources {
			for _, category := range []string{"", modrecords.CategoryPromotion, modrecords.CategoryScam, modrecords.CategoryLinkSpam, modrecords.CategoryRepetition, modrecords.CategoryPicture} {
				for _, decided := range []*time.Time{nil, &now} {
					r := source
					r.ID, r.TargetID, r.Category, r.Certainty, r.CreatedAt, r.CorrectedAt = 1<<62, 9999999999, category, modrecords.CertaintyVery, now, decided
					r.Overturned = decided != nil && source.Practice
					review := aispamReview{Page: 999, Pages: 9999, Loc: time.UTC}
					for range settingsASReviewPer {
						review.Entries = append(review.Entries, aispamReviewEntry{Record: r, Name: strings.Repeat("&", 32), Text: strings.Repeat("&", 5000)})
					}
					check(fmt.Sprintf("%s %+v", code, r), renderSettingsAISpamReview(view, review))
				}
			}
		}
		empty := renderSettingsAISpamReview(view, aispamReview{Page: 1, Pages: 1, Loc: time.UTC})
		check(code+" empty", empty)
		if !strings.Contains(empty.Text, settingsText(tr, "settings_as_review_empty")) || len(empty.Keyboard.InlineKeyboard) != 1 {
			t.Errorf("%s: empty = %q %+v", code, empty.Text, empty.Keyboard.InlineKeyboard)
		}
	}
}
