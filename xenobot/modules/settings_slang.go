package modules

import (
	"context"
	"errors"
	"html"
	"strconv"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/lorebook"
	"github.com/uasneppy/Xenobot-72/xenobot/db/slang"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// The Suggested words screen (Phase 56) is part of the Lorebook page: the words the lore writer suggested,
// each with Add, Edit and Never. It shares the page's gates (private menu, hidden in a Staff Group,
// settingsRightChangeInfo to change anything). Every press names a row ID that is read scoped to the chat, so
// a stale press changes nothing and says so. Edit asks for a new meaning by a typed reply (the typed flow
// cannot prefill an input), keeping the term; leaving it keeps the suggestion.

const (
	// settingsLorebookActSlang opens the list (field v, the page), Add, Write and Never act on row r of page v.
	settingsLorebookActSlang = "gl"
	settingsSlangActAdd      = "ga"
	settingsSlangActWrite    = "gw"
	settingsSlangActNever    = "gn"
	// settingsSlangPart is the typed part of the new meaning.
	settingsSlangPart = "g"
	// settingsSlangPageSize is how many suggestions a page shows, one row of buttons each.
	settingsSlangPageSize = 3
)

// Seams swapped in tests to inject failures.
var (
	settingsSlangWaiting = slang.Waiting
	settingsSlangCount   = slang.CountWaiting
	settingsSlangByID    = slang.ByID
	settingsSlangAccept  = slang.Accept
	settingsSlangNever   = slang.Never
)

func settingsSlangPages(n int) int { return max(1, (n+settingsSlangPageSize-1)/settingsSlangPageSize) }

// renderSettingsSlang draws one page of the suggestions. It is pure; the page is clamped to 1..pages.
func renderSettingsSlang(v settingsView, proposals []slang.Proposal, page int, notice string) settingsScreen {
	pages := settingsSlangPages(len(proposals))
	page = min(max(page, 1), pages)
	k := newSettingsKeyboard(v)
	body := []string{settingsText(v.Tr, "settings_sl_intro"), ""}
	if len(proposals) == 0 {
		body = append(body, settingsText(v.Tr, "settings_sl_empty"))
	}
	first := (page - 1) * settingsSlangPageSize
	for i := first; i < min(first+settingsSlangPageSize, len(proposals)); i++ {
		p := proposals[i]
		n := strconv.Itoa(i + 1)
		body = append(body, n+". <code>"+html.EscapeString(p.Term)+"</code>: "+html.EscapeString(p.Meaning))
		id := strconv.FormatInt(p.ID, 10)
		var row []gotgbot.InlineKeyboardButton
		for _, b := range [3][2]string{
			{"settings_btn_sl_add", settingsSlangActAdd},
			{"settings_btn_sl_edit", settingsSlangActWrite},
			{"settings_btn_sl_never", settingsSlangActNever},
		} {
			if button, ok := k.button(settingsText(v.Tr, b[0], i18n.TranslationParams{"n": n}),
				map[string]string{"a": b[1], "r": id, "v": strconv.Itoa(page)}); ok {
				row = append(row, button)
			}
		}
		k.row(row...)
	}
	if pages > 1 {
		body = append(body, "", settingsText(v.Tr, "staff_panel_page", i18n.TranslationParams{"page": page, "pages": pages}))
	}
	var pager []gotgbot.InlineKeyboardButton
	if page > 1 {
		if prev, ok := k.button(settingsText(v.Tr, "staff_panel_prev"), map[string]string{"a": settingsLorebookActSlang, "v": strconv.Itoa(page - 1)}); ok {
			pager = append(pager, prev)
		}
	}
	if page < pages {
		if next, ok := k.button(settingsText(v.Tr, "staff_panel_next"), map[string]string{"a": settingsLorebookActSlang, "v": strconv.Itoa(page + 1)}); ok {
			pager = append(pager, next)
		}
	}
	k.row(pager...)
	k.navRowBack(false, map[string]string{"a": settingsLorebookActPager, "v": "1"})
	return k.screen(settingsCompose(v, "settings_page_lorebook", body, notice, false))
}

// settingsSlangDraw reads the suggestions and draws page; a read error is the cannot-open edit.
func settingsSlangDraw(p *settingsPress, page int, notice string) *settingsScreen {
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	proposals, err := settingsSlangWaiting(ctx, p.group.Id)
	if err != nil {
		log.Warnf("[Settings] the slang suggestions of chat %d could not be read: %s", p.group.Id, aiUsageErrClass(err))
		p.cannotOpen()
		return nil
	}
	screen := renderSettingsSlang(p.view(), proposals, page, notice)
	return &screen
}

func settingsSlangRunList(p *settingsPress) *settingsScreen {
	page, _ := settingsListPageField(p.fields)
	return settingsSlangDraw(p, page, "")
}

// settingsSlangRow reads the suggestion the press names; a gone one redraws the list and says so.
func settingsSlangRow(p *settingsPress) (*slang.Proposal, *settingsScreen) {
	id, _ := settingsListParseID(p.fields["r"])
	page, _ := settingsListPageField(p.fields)
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	proposal, err := settingsSlangByID(ctx, p.group.Id, id)
	if err != nil {
		log.Warnf("[Settings] a slang suggestion of chat %d could not be read: %s", p.group.Id, aiUsageErrClass(err))
		p.cannotOpen()
		return nil, nil
	}
	if proposal == nil {
		p.answer("", false)
		return nil, settingsSlangDraw(p, page, settingsNoticeWarn(settingsText(p.tr, "settings_sl_gone")))
	}
	return proposal, nil
}

// settingsSlangAddNotice is the notice of an accept, and whether it made the entry.
func settingsSlangAddNotice(tr *i18n.Translator, term string, res lorebook.AddResult, err error) (string, bool) {
	switch {
	case errors.Is(err, lorebook.ErrLexicalViolation):
		return settingsNoticeWarn(settingsText(tr, "settings_pf_refuse_lexical")), false
	case err != nil:
		return settingsNoticeWarn(settingsText(tr, "common_settings_save_failed")), false
	}
	switch res {
	case lorebook.Added:
		return settingsNoticeOK(settingsListEntryText(tr, "settings_sl_added", "title", term)), true
	case lorebook.Duplicate:
		return settingsNoticeWarn(settingsLorebookExistsText(tr, term)), false
	case lorebook.Full:
		return settingsNoticeWarn(settingsLorebookCapText(tr)), false
	default:
		return settingsNoticeWarn(settingsText(tr, "settings_sl_gone")), false
	}
}

func settingsSlangRunAdd(p *settingsPress) *settingsScreen {
	proposal, gone := settingsSlangRow(p)
	if proposal == nil {
		return gone
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	res, err := settingsSlangAccept(ctx, p.group.Id, proposal.ID, proposal.Term, proposal.Meaning, p.query.From.Id)
	notice, added := settingsSlangAddNotice(p.tr, proposal.Term, res, err)
	if added {
		log.Infof("[Settings] user %d added a slang suggestion to the lorebook of chat %d", p.query.From.Id, p.group.Id)
	} else if err != nil {
		log.Warnf("[Settings] adding a slang suggestion of chat %d failed: %s", p.group.Id, aiUsageErrClass(err))
	}
	p.answer("", false)
	page, _ := settingsListPageField(p.fields)
	return settingsSlangDraw(p, page, notice)
}

func settingsSlangRunNever(p *settingsPress) *settingsScreen {
	proposal, gone := settingsSlangRow(p)
	if proposal == nil {
		return gone
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	changed, err := settingsSlangNever(ctx, p.group.Id, proposal.ID)
	notice := settingsNoticeOK(settingsListEntryText(p.tr, "settings_sl_never_done", "title", proposal.Term))
	switch {
	case err != nil:
		log.Warnf("[Settings] refusing a slang suggestion of chat %d failed: %s", p.group.Id, aiUsageErrClass(err))
		notice = settingsNoticeWarn(settingsText(p.tr, "common_settings_save_failed"))
	case !changed:
		notice = settingsNoticeWarn(settingsText(p.tr, "settings_sl_gone"))
	}
	p.answer("", false)
	page, _ := settingsListPageField(p.fields)
	return settingsSlangDraw(p, page, notice)
}

// renderSettingsSlangPrompt asks for the new meaning, showing the term and the suggested one.
func renderSettingsSlangPrompt(v settingsView, proposal slang.Proposal, until time.Time, replaced bool) settingsScreen {
	body := []string{
		settingsListEntryText(v.Tr, "settings_lb_title_line", "title", proposal.Term),
		settingsLorebookSpliceHTML(v.Tr, "settings_sl_suggested", "meaning", html.EscapeString(proposal.Meaning)),
		"",
		settingsText(v.Tr, "settings_sl_wait", i18n.TranslationParams{"max": lorebook.MaxContentRunes}),
		"",
		settingsText(v.Tr, "settings_edit_wait_footer", i18n.TranslationParams{"time": formatChatTime(until, chatClockOf(v.GroupID), "15:04")}),
	}
	if replaced {
		body = append(body, "", settingsText(v.Tr, "settings_edit_replaced_note"))
	}
	k := newSettingsKeyboard(v)
	if cancel, ok := k.button(settingsText(v.Tr, "settings_btn_edit_cancel"), map[string]string{"a": settingsLorebookActCancel, "t": settingsSlangPart}); ok {
		k.row(cancel)
	}
	return k.screen(settingsCompose(v, "settings_page_lorebook", body, "", false))
}

func settingsSlangRunWrite(p *settingsPress) *settingsScreen {
	proposal, gone := settingsSlangRow(p)
	if proposal == nil {
		return gone
	}
	nonce, err := newSettingsInputNonce()
	if err != nil {
		log.Errorf("[Settings] no nonce for a slang wait in chat %d: %s", p.group.Id, aiUsageErrClass(err))
		p.answer(settingsText(p.tr, "settings_entries_add_unavailable"), true)
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	until := time.Now().Add(settingsInputTTL)
	previous, err := settingsInputSetEntry(ctx, p.query.From.Id, settingsInputWait{
		GroupID:     p.group.Id,
		Page:        settingsPageLorebook,
		Part:        settingsSlangPart,
		PromptMsgID: p.query.Message.GetMessageId(),
		Nonce:       nonce,
		ExpiresAt:   until,
		EntryID:     proposal.ID,
	})
	if err != nil {
		if !errors.Is(err, errSettingsInputUnavailable) {
			log.Warnf("[Settings] the slang wait of user %d for chat %d could not be written: %s", p.query.From.Id, p.group.Id, chatRedisErrClass(err))
		}
		p.answer(settingsText(p.tr, "settings_entries_add_unavailable"), true)
		return nil
	}
	screen := renderSettingsSlangPrompt(p.view(), *proposal, until,
		settingsEditWaitReplaced(previous, p.group.Id, settingsPageLorebook, settingsSlangPart))
	return &screen
}

// settingsSlangTyped stores the admin's own meaning: the entry is made and the suggestion deleted together.
func settingsSlangTyped(r *settingsInputReply) {
	if r.wait.EntryID <= 0 {
		r.end("settings_check_failed")
		return
	}
	if r.msg.Text == "" {
		r.refuse(r.text("settings_edit_refuse_need_text"))
		return
	}
	if refusal := settingsLorebookCheckPlain(r.msg.Text, r.tr); refusal != "" {
		r.refuse(refusal)
		return
	}
	claim, claimed := r.claimWait()
	if !claimed {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	proposal, err := settingsSlangByID(ctx, r.wait.GroupID, r.wait.EntryID)
	if err != nil {
		log.Warnf("[Settings] a slang suggestion of chat %d could not be read: %s", r.wait.GroupID, aiUsageErrClass(err))
		r.releaseWait(claim)
		r.refuse(r.text("common_settings_save_failed"))
		return
	}
	if proposal == nil {
		r.finishWait(claim)
		r.plain(r.endText(r.text("settings_sl_gone")))
		return
	}
	res, err := settingsSlangAccept(ctx, r.wait.GroupID, proposal.ID, proposal.Term, memberReqStripBidi(r.msg.Text), r.user.Id)
	notice, added := settingsSlangAddNotice(r.tr, proposal.Term, res, err)
	switch {
	case added:
		r.finishWait(claim)
		log.Infof("[Settings] user %d added a slang suggestion to the lorebook of chat %d", r.user.Id, r.wait.GroupID)
		r.sendSavedList(settingsLorebookDef(), proposal.Term, notice)
		r.closePrompt()
	case errors.Is(err, lorebook.ErrLexicalViolation):
		r.releaseWait(claim)
		r.refuse(r.text("settings_pf_refuse_lexical"))
	case err != nil:
		log.Errorf("[Settings] adding a slang suggestion of chat %d failed for user %d: %s", r.wait.GroupID, r.user.Id, aiUsageErrClass(err))
		r.releaseWait(claim)
		r.refuse(r.text("common_settings_save_failed"))
	default:
		// Taken title, full lorebook or a suggestion already gone: the wait ends, the suggestion stays.
		r.finishWait(claim)
		reason := r.text("settings_sl_gone")
		switch res {
		case lorebook.Duplicate:
			reason = settingsLorebookExistsText(r.tr, proposal.Term)
		case lorebook.Full:
			reason = settingsLorebookCapText(r.tr)
		}
		r.plain(r.endText(reason))
	}
}

// settingsSlangActions are the Suggested words actions of the Lorebook page.
func settingsSlangActions() map[string]settingsPageAction {
	row := func(right settingsRight, run func(*settingsPress) *settingsScreen) settingsPageAction {
		return settingsPageAction{
			Fields: []string{"r", "v"},
			Right:  right,
			Validate: func(fields map[string]string) bool {
				_, idOK := settingsListParseID(fields["r"])
				_, pageOK := settingsListPageField(fields)
				return settingsListPrivateField(fields) && idOK && pageOK
			},
			Run: run,
		}
	}
	return map[string]settingsPageAction{
		settingsLorebookActSlang: {
			Fields: []string{"v"},
			Right:  settingsRightAdmin,
			Validate: func(fields map[string]string) bool {
				_, ok := settingsListPageField(fields)
				return settingsListPrivateField(fields) && ok
			},
			Run: settingsSlangRunList,
		},
		settingsSlangActAdd:   row(settingsRightChangeInfo, settingsSlangRunAdd),
		settingsSlangActWrite: row(settingsRightChangeInfo, settingsSlangRunWrite),
		settingsSlangActNever: row(settingsRightChangeInfo, settingsSlangRunNever),
	}
}
