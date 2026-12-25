//go:build testtools

package modules

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modtuning"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

const whyStaffTitle = "SENTINEL-STAFF-GROUP"

func TestWhyCommand(t *testing.T) {
	e := newHistoryEnv(t)
	member := e.target
	untitled := uniqueModuleChatID()
	staffChat := uniqueModuleChatID()
	t.Cleanup(func() {
		db.DB.Where("chat_id IN ?", []int64{untitled, e.chat.Id}).Delete(&models.ChatModRecord{})
		db.DB.Where("chat_id IN ?", []int64{staffChat, untitled, e.chat.Id}).Delete(&models.Chat{})
		db.DB.Where("chat_id = ?", e.chat.Id).Delete(&models.ChatManualDefaults{})
	})
	for id, title := range map[int64]string{e.chat.Id: "Grp<b>&", staffChat: whyStaffTitle} {
		if err := db.DB.Create(&models.Chat{ChatId: id, ChatName: title}).Error; err != nil {
			t.Fatalf("create chat: %v", err)
		}
	}
	if err := db.DB.Create(&models.Chat{ChatId: untitled, Users: models.Int64Array{member.Id}}).Error; err != nil {
		t.Fatalf("create chat: %v", err)
	}
	if err := modtuning.SetAppealURL(t.Context(), e.chat.Id, "https://example.org/appeal", e.admin.Id); err != nil {
		t.Fatalf("SetAppealURL: %v", err)
	}
	pm := gotgbot.Chat{Id: member.Id, Type: "private", FirstName: member.FirstName}
	ask := func() moduleBotCall {
		t.Helper()
		before := len(e.privateTo(member.Id))
		e.sendIn(pm, member, "/why")
		sent := e.privateTo(member.Id)
		if len(sent) != before+1 {
			t.Fatalf("/why sends = %d, want %d", len(sent), before+1)
		}
		return sent[before]
	}

	if got := fmt.Sprint(ask().Params["text"]); !historyIsText(got, "why_nothing") {
		t.Fatalf("empty /why = %q", got)
	}

	now := time.Now()
	past, future := now.Add(-time.Minute), now.Add(time.Hour)
	add := func(chat int64, r modrecords.Record) {
		r.ChatID, r.TargetID = chat, member.Id
		if r.ActorKind == "" {
			r.ActorKind, r.ActorID, r.Source = modrecords.ActorAdmin, e.admin.Id, modrecords.SourceCommand
		}
		historyAdd(t, r)
	}
	add(e.chat.Id, modrecords.Record{Action: modrecords.ActionWarn, Reason: "warnreason <b>&"})
	add(e.chat.Id, modrecords.Record{Action: modrecords.ActionMute, Reason: "endedmute", UntilAt: &past})
	add(e.chat.Id, modrecords.Record{Action: modrecords.ActionKick, Reason: "livekick", UntilAt: &future})
	add(untitled, modrecords.Record{Action: modrecords.ActionBan, ActorKind: modrecords.ActorStaff, ActorID: e.admin.Id, Source: modrecords.SourceStaff, Reason: "secretstaff " + whyStaffTitle})
	add(e.chat.Id, modrecords.Record{Action: modrecords.ActionUnban, Reason: "notshown-unban"})
	add(e.chat.Id, modrecords.Record{Action: modrecords.ActionWarn, Reason: "notshown-old", CreatedAt: now.Add(-31 * 24 * time.Hour)})
	add(e.chat.Id, modrecords.Record{Action: modrecords.ActionWarn, Reason: "notshown-corrected", CorrectedAt: &past, CorrectedBy: e.admin.Id})

	sent := ask()
	text := fmt.Sprint(sent.Params["text"])
	for _, want := range []string{"Grp&lt;b&gt;&amp;", "warnreason &lt;b&gt;&amp;", "endedmute", "livekick"} {
		if !strings.Contains(text, want) {
			t.Errorf("/why lacks %q:\n%s", want, text)
		}
	}
	for _, bad := range []string{
		"notshown", "secretstaff", whyStaffTitle, "Ad<b>min", "Ad&lt;b&gt;min", strconv.FormatInt(e.admin.Id, 10),
		strconv.FormatInt(e.chat.Id, 10), strconv.FormatInt(untitled, 10), "tg://user",
	} {
		if strings.Contains(text, bad) {
			t.Errorf("/why holds %q:\n%s", bad, text)
		}
	}
	found := false
	for _, code := range historyLanguages {
		tr := i18n.MustNewTranslator(code)
		ended, _ := tr.GetString("why_ended")
		aGroup, _ := tr.GetString("why_a_group")
		found = found || strings.Contains(text, ended) && strings.Contains(text, aGroup)
	}
	if !found {
		t.Errorf("/why lacks the ended mark or the untitled group:\n%s", text)
	}
	buttons := historyButtons(sent)
	if len(buttons) != 1 || buttons[0].Url != "https://example.org/appeal" {
		t.Errorf("appeal buttons = %+v", buttons)
	}

	e.send(member, "/why")
	replies := e.privateTo(e.chat.Id)
	group := replies[len(replies)-1]
	got := fmt.Sprint(group.Params["text"])
	gb := historyButtons(group)
	if !historyIsText(got, "why_private") || strings.Contains(got, "warnreason") || len(gb) != 1 || gb[0].Url != "https://t.me/XenobotTestBot?start=why" {
		t.Errorf("group /why = %q buttons %+v", got, gb)
	}

	before := len(e.privateTo(member.Id))
	msg := &gotgbot.Message{MessageId: 900, Date: 1, Chat: pm, From: &member, Text: "/start why"}
	_ = HandleDeepLink(e.bot, ext.NewContext(e.bot, &gotgbot.Update{UpdateId: 900, Message: msg}, nil), &member, "why")
	deep := e.privateTo(member.Id)
	if len(deep) != before+1 || !strings.Contains(fmt.Sprint(deep[before].Params["text"]), "livekick") {
		t.Errorf("deep link sends = %v", deep[before:])
	}
}

// TestWhyNamesTheRuleAndSaysWhenRowsAreLeftOut: a rule's row has no reason, so it names the rule;
// an admin's command and a Staff Group action name none; rows past the twentieth are announced.
func TestWhyNamesTheRuleAndSaysWhenRowsAreLeftOut(t *testing.T) {
	e := newHistoryEnv(t)
	member := e.target
	seedChatUsers(t, e.chat.Id, member.Id) // the staff ban below is of a member
	pm := gotgbot.Chat{Id: member.Id, Type: "private", FirstName: member.FirstName}
	ask := func() string {
		t.Helper()
		before := len(e.privateTo(member.Id))
		e.sendIn(pm, member, "/why")
		sent := e.privateTo(member.Id)
		if len(sent) != before+1 {
			t.Fatalf("/why sends = %d, want %d", len(sent), before+1)
		}
		return fmt.Sprint(sent[before].Params["text"])
	}
	// The member's language is whichever one the title is in.
	said := func(text, key string, params ...i18n.TranslationParams) bool {
		for _, code := range historyLanguages {
			tr := i18n.MustNewTranslator(code)
			if title, _ := tr.GetString("why_title"); !strings.HasPrefix(text, title) {
				continue
			}
			want, _ := tr.GetString(key, params...)
			return strings.Contains(text, want)
		}
		t.Fatalf("no language has the title of %q", text)
		return false
	}
	add := func(r modrecords.Record) {
		r.ChatID, r.TargetID = e.chat.Id, member.Id
		historyAdd(t, r)
	}
	ruleLines := func(text string) int {
		n := 0
		for _, rule := range []string{"modlog_rule_flood", "modlog_rule_captcha", "modlog_rule_blacklist"} {
			for _, code := range historyLanguages {
				word, _ := i18n.MustNewTranslator(code).GetString(rule)
				if said(text, "modlog_rule", i18n.TranslationParams{"rule": word}) {
					n++
					break
				}
			}
		}
		return n
	}

	add(modrecords.Record{ActorKind: modrecords.ActorAdmin, ActorID: e.admin.Id, Action: modrecords.ActionWarn, Source: modrecords.SourceCommand})
	add(modrecords.Record{ActorKind: modrecords.ActorStaff, ActorID: e.admin.Id, Action: modrecords.ActionBan, Source: modrecords.SourceStaff})
	if text := ask(); ruleLines(text) != 0 {
		t.Errorf("an admin's or a staff row names a rule:\n%s", text)
	}
	add(modrecords.Record{ActorKind: modrecords.ActorRule, Action: modrecords.ActionMute, Source: modrecords.SourceFlood})
	add(modrecords.Record{ActorKind: modrecords.ActorRule, Action: modrecords.ActionKick, Source: modrecords.SourceCaptcha})
	if text := ask(); ruleLines(text) != 2 {
		t.Errorf("flood and captcha rows do not name their rules:\n%s", text)
	}

	for range whyMaxRows - 4 {
		add(modrecords.Record{ActorKind: modrecords.ActorRule, Action: modrecords.ActionWarn, Source: modrecords.SourceWarnLimit})
	}
	if text := ask(); said(text, "why_more") || strings.Count(text, "• ") != whyMaxRows {
		t.Errorf("exactly %d rows: %d shown, or older rows announced:\n%s", whyMaxRows, strings.Count(text, "• "), text)
	}
	add(modrecords.Record{ActorKind: modrecords.ActorRule, Action: modrecords.ActionWarn, Source: modrecords.SourceWarnLimit})
	if text := ask(); !said(text, "why_more") || strings.Count(text, "• ") != whyMaxRows {
		t.Errorf("one row more: %d shown, want %d and the note:\n%s", strings.Count(text, "• "), whyMaxRows, text)
	}
}

// TestWhyIsNotFilledFromAnotherGroup: a group that banned the member again and again, with reasons that fill the
// message, does not hide what another group did; one that never saw them, and its appeal button, is not shown.
func TestWhyIsNotFilledFromAnotherGroup(t *testing.T) {
	e := newHistoryEnv(t)
	member := e.target
	loud, strange := uniqueModuleChatID(), uniqueModuleChatID()
	t.Cleanup(func() {
		db.DB.Where("chat_id IN ?", []int64{loud, strange}).Delete(&models.ChatModRecord{})
		db.DB.Where("chat_id IN ?", []int64{loud, strange}).Delete(&models.Chat{})
		db.DB.Where("chat_id = ?", strange).Delete(&models.ChatManualDefaults{})
	})
	seedChatUsers(t, loud, member.Id)
	seedChatUsers(t, strange, e.admin.Id)
	if err := modtuning.SetAppealURL(t.Context(), strange, "https://example.org/phish", e.admin.Id); err != nil {
		t.Fatalf("SetAppealURL: %v", err)
	}
	now := time.Now()
	add := func(chat int64, action, reason string, at time.Time) {
		historyAdd(t, modrecords.Record{
			ChatID: chat, TargetID: member.Id, ActorKind: modrecords.ActorAdmin, ActorID: e.admin.Id,
			Source: modrecords.SourceCommand, Action: action, Reason: reason, CreatedAt: at,
		})
	}
	add(e.chat.Id, modrecords.ActionMute, "the real one", now.Add(-24*time.Hour))
	for i := range whyMaxRows {
		at := now.Add(-time.Duration(i) * time.Minute)
		add(loud, modrecords.ActionBan, "loud "+strings.Repeat("😀", 200), at)
		add(strange, modrecords.ActionBan, "strange", at)
	}
	e.sendIn(gotgbot.Chat{Id: member.Id, Type: "private", FirstName: member.FirstName}, member, "/why")
	sent := e.privateTo(member.Id)
	text := fmt.Sprint(sent[len(sent)-1].Params["text"])
	if !strings.Contains(text, "the real one") || !strings.Contains(text, "loud ") || strings.Contains(text, "strange") {
		t.Errorf("/why lacks a row of a group they were in, or has one of a group they never were in:\n%s", text)
	}
	if buttons := historyButtons(sent[len(sent)-1]); len(buttons) != 0 {
		t.Errorf("buttons = %+v, want no appeal link of the strange group", buttons)
	}
}

// TestWhyAIDeletions: the messages the AI spam filter deleted, and texts an admin had marked, are listed as
// deletions that name the rule and nothing else, with one line that sends the member to an admin. So are, without
// that line, the ones a rule deleted and did not punish for, a blocked word or a blocked source included. What was
// only practice or doubt, what an admin called wrong and what an admin deleted by hand is not.
func TestWhyAIDeletions(t *testing.T) {
	e := newHistoryEnv(t)
	withRealLocales(t)
	member := e.target
	pm := gotgbot.Chat{Id: member.Id, Type: "private", FirstName: member.FirstName}
	if err := lang.ChangeUserLanguage(member.Id, "en"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB.Where("user_id = ?", member.Id).Delete(&models.User{}) })
	ask := func() string {
		t.Helper()
		before := len(e.privateTo(member.Id))
		e.sendIn(pm, member, "/why")
		sent := e.privateTo(member.Id)
		if len(sent) != before+1 {
			t.Fatalf("/why sends = %d, want %d", len(sent), before+1)
		}
		return fmt.Sprint(sent[before].Params["text"])
	}
	const hint = "If I took one of these messages for spam by mistake, write to an admin of the group."
	add := func(r modrecords.Record) int64 {
		t.Helper()
		r.ChatID, r.TargetID = e.chat.Id, member.Id
		id, err := modrecords.Add(t.Context(), r)
		if err != nil {
			t.Fatalf("modrecords.Add: %v", err)
		}
		return id
	}
	ai := modrecords.Record{
		ActorKind: modrecords.ActorAI, Action: modrecords.ActionDelete, Source: modrecords.SourceAISpam,
		Category: modrecords.CategoryScam, Certainty: modrecords.CertaintyVery,
	}
	mark := modrecords.Record{ActorKind: modrecords.ActorRule, Action: modrecords.ActionDelete, Source: modrecords.SourceSpamMark}

	practice, doubt, byHand := ai, ai, ai
	practice.Practice = true
	doubt.Source, doubt.Practice = modrecords.SourceAIDoubt, true
	byHand.ActorKind, byHand.ActorID, byHand.Category, byHand.Certainty = modrecords.ActorAdmin, e.admin.Id, "", ""
	for _, r := range []modrecords.Record{practice, doubt, byHand} {
		add(r)
	}
	wrong := add(ai)
	if err := modrecords.Overturn(t.Context(), wrong); err != nil {
		t.Fatal(err)
	}
	if got := ask(); got != "There is nothing about you from the last 30 days." {
		t.Errorf("/why = %q, want nothing", got)
	}

	for _, rule := range []string{modrecords.SourceNewcomer, modrecords.SourceBlacklist, modrecords.SourceFwdBlock} {
		add(modrecords.Record{ActorKind: modrecords.ActorRule, Action: modrecords.ActionDelete, Source: rule})
	}
	if got := ask(); strings.Contains(got, hint) || strings.Count(got, "• ") != 3 {
		t.Errorf("/why = %q, want the three rules' deletions and nobody to write to", got)
	}
	right := ai
	now := time.Now()
	right.CorrectedAt, right.CorrectedBy = &now, e.admin.Id
	add(ai)
	add(right) // an admin agreed with it
	add(mark)
	got := ask()
	for want, n := range map[string]int{"Rule: AI spam filter": 2, "Rule: text an admin marked as spam": 1, "Rule: blocklist": 1, "Rule: forward blocklist": 1, "• ": 6, hint: 1} {
		if strings.Count(got, want) != n {
			t.Errorf("%q is there %d times, want %d:\n%s", want, strings.Count(got, want), n, got)
		}
	}
	for _, bad := range []string{"scam", "sure", "verdict", strconv.FormatInt(e.admin.Id, 10)} {
		if strings.Contains(got, bad) {
			t.Errorf("/why holds %q:\n%s", bad, got)
		}
	}
}

// The line that sends to an admin always fits, also when it is the rows that fill the message.
func TestWhyHintFits(t *testing.T) {
	withRealLocales(t)
	for _, code := range historyLanguages {
		tr := i18n.MustNewTranslator(code)
		a := whyAnswer{titles: map[int64]string{}, clocks: map[int64]*time.Location{}, appeals: map[int64]string{}, now: time.Now(), more: true}
		for i := range whyMaxRows {
			chatID := int64(-1000 - i)
			a.titles[chatID], a.clocks[chatID] = strings.Repeat("Ж", 64), time.UTC
			a.rows = append(a.rows, modrecords.Record{
				ID: int64(i), ChatID: chatID, ActorKind: modrecords.ActorAI, Action: modrecords.ActionDelete,
				Source: modrecords.SourceAISpam, CreatedAt: time.Now(),
			}, modrecords.Record{
				ID: int64(100 + i), ChatID: chatID, ActorKind: modrecords.ActorAdmin, Action: modrecords.ActionMute,
				Source: modrecords.SourceCommand, Reason: strings.Repeat("Ж", 400), CreatedAt: time.Now(),
			})
		}
		text, _ := whyRender(tr, a)
		if n := visibleUnits(text); n > historyMaxUnits {
			t.Errorf("%s: %d units, want at most %d", code, n, historyMaxUnits)
		}
		// With only deletions there is room for them, and the line is there.
		var deletions []modrecords.Record
		for _, r := range a.rows {
			if r.Action == modrecords.ActionDelete {
				deletions = append(deletions, r)
			}
		}
		a.rows = deletions
		if text, _ = whyRender(tr, a); !strings.Contains(text, settingsText(tr, "why_ai_hint")) || visibleUnits(text) > historyMaxUnits {
			t.Errorf("%s: %d units, hint there %v", code, visibleUnits(text), strings.Contains(text, settingsText(tr, "why_ai_hint")))
		}
	}
}
