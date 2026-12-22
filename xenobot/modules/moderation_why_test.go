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
		db.DB.Where("chat_id IN ?", []int64{staffChat, e.chat.Id}).Delete(&models.Chat{})
		db.DB.Where("chat_id = ?", e.chat.Id).Delete(&models.ChatManualDefaults{})
	})
	for id, title := range map[int64]string{e.chat.Id: "Grp<b>&", staffChat: whyStaffTitle} {
		if err := db.DB.Create(&models.Chat{ChatId: id, ChatName: title}).Error; err != nil {
			t.Fatalf("create chat: %v", err)
		}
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
