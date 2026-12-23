package modules

import (
	"cmp"
	"context"
	"html"
	"strconv"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/modevidence"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/extraction"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
)

// The review list of the AI spam page (Phase 58): the filter's newest decisions, practice, doubtful messages
// and marked texts included. It shows members' texts, so it needs the right of the correction buttons and
// exists only in private. A number opens the message through the spam| button spamLook, which checks the
// presser again.

const (
	// settingsActASReview opens page v of the list, from 1.
	settingsActASReview = "ak"
	settingsASReviewPer = 5
	// settingsASReviewRunes is how much of a text the list shows: the most that fits a page of the worst case.
	settingsASReviewRunes = 69
)

type aispamReviewEntry struct {
	Record modrecords.Record
	Name   string // plain, "" when unknown
	Text   string // plain, "" when it is no longer kept
}

type aispamReview struct {
	Entries     []aispamReviewEntry
	Page, Pages int
	Loc         *time.Location
}

// settingsASReviewRead reads one page of the list. A variable only so a test can fail it.
var settingsASReviewRead = aispamReviewPage

// aispamReviewPage reads page of the chat's decisions; a page past the end is the last one.
func aispamReviewPage(ctx context.Context, chatID int64, page int) (aispamReview, error) {
	out := aispamReview{Page: 1, Pages: 1, Loc: chatClock(ctx, chatID)}
	total, err := modrecords.CountAIDecisions(ctx, chatID)
	if err != nil || total == 0 {
		return out, err
	}
	out.Pages = (total + settingsASReviewPer - 1) / settingsASReviewPer
	out.Page = min(max(page, 1), out.Pages)
	rows, err := modrecords.ListAIDecisions(ctx, chatID, (out.Page-1)*settingsASReviewPer, settingsASReviewPer)
	if err != nil {
		return out, err
	}
	for _, r := range rows {
		evidence, err := aispamReviewText(ctx, r)
		if err != nil {
			return out, err
		}
		entry := aispamReviewEntry{Record: r}
		_, entry.Name, _ = extraction.GetUserInfo(r.TargetID)
		if evidence != nil {
			entry.Text = cmp.Or(evidence.Text, evidence.Links)
		}
		out.Entries = append(out.Entries, entry)
	}
	return out, nil
}

// aispamReviewText is a decision's kept text, nil when it is gone. Past modEvidenceLife a text is kept only to
// improve the filter, not for the group's admins.
func aispamReviewText(ctx context.Context, r modrecords.Record) (*modevidence.Evidence, error) {
	if time.Since(r.CreatedAt) >= modEvidenceLife {
		return nil, nil
	}
	return modevidence.Get(ctx, r.ID)
}

func settingsASRunReview(p *settingsPress) *settingsScreen {
	page, _ := settingsParseNumber(p.fields["v"], 4)
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	review, err := settingsASReviewRead(ctx, p.group.Id, page)
	if err != nil {
		log.Warnf("[Settings] AI spam decisions of chat %d could not be read: %s", p.group.Id, escalationErrClass(err))
		p.cannotOpen()
		return nil
	}
	screen := renderSettingsAISpamReview(p.view(), review)
	return &screen
}

// aispamDecisionWords say what the filter did with a message and why: "Deleted · scam, very sure".
func aispamDecisionWords(tr *i18n.Translator, r modrecords.Record) string {
	key := "spam_state_deleted"
	switch {
	case r.Source == modrecords.SourceAIDoubt && r.CorrectedAt != nil && !r.Overturned:
		// An admin called it spam, which deletes it. The line of their answer says the rest.
		return cmp.Or(aispamVerdictWords(tr, r.Category, r.Certainty), settingsText(tr, "spam_admin_spam"))
	case r.Source == modrecords.SourceAIDoubt:
		key = "spam_state_left"
	case r.Practice:
		key = "spam_state_practice"
	}
	why := aispamVerdictWords(tr, r.Category, r.Certainty)
	if r.Source == modrecords.SourceSpamMark {
		why = settingsText(tr, modLogRuleKeys[r.Source])
	}
	if why == "" {
		return settingsText(tr, key) // decided before the kinds were stored
	}
	return settingsText(tr, key) + " · " + why
}

// aispamAnswerWords say what an admin decided about a record.
func aispamAnswerWords(tr *i18n.Translator, r modrecords.Record) string {
	switch {
	case r.CorrectedAt == nil:
		return settingsText(tr, "spam_admin_open")
	case r.Overturned:
		return settingsText(tr, "spam_admin_good")
	}
	return settingsText(tr, "spam_admin_spam")
}

// renderSettingsAISpamReview draws the list. It is pure.
func renderSettingsAISpamReview(v settingsView, s aispamReview) settingsScreen {
	k := newSettingsKeyboard(v)
	var body []string
	var open []gotgbot.InlineKeyboardButton
	for i, e := range s.Entries {
		number := strconv.Itoa((s.Page-1)*settingsASReviewPer + i + 1)
		name := html.EscapeString(cmp.Or(plainName(e.Name), strconv.FormatInt(e.Record.TargetID, 10)))
		if !e.Record.TargetIsChat && plainName(e.Name) != "" {
			name = formatting.MentionHtml(e.Record.TargetID, plainName(e.Name)) // so a name that is a link opens the person
		}
		text := settingsText(v.Tr, "spam_text_gone")
		if start := strings.Join(strings.Fields(memberReqStripBidi(e.Text)), " "); start != "" {
			// As code its links and commands cannot be tapped, as in the log post.
			text = "<code>" + html.EscapeString(spamCut(start, settingsASReviewRunes)) + "</code>"
		}
		body = append(body,
			"<b>"+number+".</b> "+recordDate(e.Record.CreatedAt, s.Loc)+" · "+name,
			aispamDecisionWords(v.Tr, e.Record), text, aispamAnswerWords(v.Tr, e.Record), "")
		open = append(open, gotgbot.InlineKeyboardButton{Text: "🔎 " + number, CallbackData: spamData(spamLook, e.Record.ID)})
	}
	if len(body) == 0 {
		body = append(body, settingsText(v.Tr, "settings_as_review_empty"))
	} else {
		body = append(body, settingsText(v.Tr, "settings_as_review_hint"))
	}
	k.row(open...)
	var pager []gotgbot.InlineKeyboardButton
	turn := func(key string, page int) {
		if button, ok := k.button(settingsText(v.Tr, key), map[string]string{"a": settingsActASReview, "v": strconv.Itoa(page)}); ok {
			pager = append(pager, button)
		}
	}
	if s.Page > 1 {
		turn("staff_panel_prev", s.Page-1)
	}
	if s.Page < s.Pages {
		turn("staff_panel_next", s.Page+1)
	}
	k.row(pager...)
	k.navRowBack(false, map[string]string{"a": settingsActOpen, "p": settingsPageAISpam})
	return k.screen(settingsCompose(v, "settings_page_as_review", body, "", false))
}

// spamShowLook turns the list into the view of one of its messages: the whole kept text, the buttons a decision
// needs or that are left after one, and Back to the page of the list that holds it.
func spamShowLook(b *gotgbot.Bot, press *correctionPress, rec *modrecords.Record) {
	evidence, err := aispamReviewText(press.ctx, *rec)
	if err != nil {
		log.Warnf("[AISpam] the text of record %d could not be read: %s", rec.ID, escalationErrClass(err))
		return
	}
	newer, err := modrecords.AIDecisionsAfter(press.ctx, *rec)
	if err != nil {
		log.Warnf("[AISpam] the place of record %d could not be read: %s", rec.ID, escalationErrClass(err))
		return
	}
	line := aispamDecisionWords(press.tr, *rec)
	var row []gotgbot.InlineKeyboardButton
	if rec.CorrectedAt == nil {
		if spamDeletedByAI(rec) {
			row = append(row, spamButton(press.tr, "spam_btn_right", spamRight, rec.ID))
		}
		row = append(row, spamButtons(press.tr, *rec)...)
	} else {
		line += "\n" + aispamAnswerWords(press.tr, *rec)
		if evidence != nil && evidence.Repost == modevidence.RepostOffered {
			row = append(row, spamButton(press.tr, spamNextLabels[spamRepost], spamRepost, rec.ID))
		}
		if rec.Overturned && spamTrustable(rec) {
			row = append(row, spamButton(press.tr, spamNextLabels[spamTrust], spamTrust, rec.ID))
		}
	}
	back := gotgbot.InlineKeyboardButton{
		Text: settingsText(press.tr, "settings_btn_back"),
		CallbackData: encodeCallbackData(settingsCallbackNamespace, map[string]string{
			"a": settingsActASReview, "c": strconv.FormatInt(rec.ChatID, 10), "v": strconv.Itoa(newer/settingsASReviewPer + 1),
		}),
	}
	spamShowMessage(b, press, rec, line, "spam_text_gone", evidence, row, back)
}
