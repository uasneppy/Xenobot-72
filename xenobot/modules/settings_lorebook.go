package modules

import (
	"context"
	"errors"
	"html"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/lorebook"
	"github.com/uasneppy/Xenobot-72/xenobot/db/staff"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// The Lorebook page of the settings menu (page lb, Phase 49, P49-08) is an OffMain, private-only
// table of the list engine (settings_list.go) reached from the Personality sub-page and hidden in
// Staff Groups (fail closed). Entries add via two-step plain text (title, then content) and edit
// their keys and timing options on the entry screen (Task 11).

const (
	// settingsPageLorebook is the p value of the Lorebook page.
	settingsPageLorebook = "lb"
	// settingsLorebookLineMax caps each title and key list on the list screen in runes.
	settingsLorebookLineMax = 24
	// settingsLorebookContentMaxUTF16 and settingsLorebookKeysMaxUTF16 bound the HTML-escaped text
	// shown on one entry screen so worst-case `&`/`<`/`>` across all fields never overflows Telegram's limit.
	settingsLorebookContentMaxUTF16 = 1600
	settingsLorebookKeysMaxUTF16    = 250

	// settingsLorebookAct* are the Lorebook list and entry screen action codes (verified collision-free).
	settingsLorebookActPager  = "ug"
	settingsLorebookActAsk    = "ux"
	settingsLorebookActYes    = "ud"
	settingsLorebookActAdd    = "un"
	settingsLorebookActCancel = "uc"
	settingsLorebookActEntry  = "ue"
	settingsLorebookActSet    = "us"
	settingsLorebookActKeys   = "uk"
)

// Seams swapped in tests to inject failures or inspect calls without mocking SQL directly.
var (
	settingsLorebookGetFresh    = lorebook.GetFresh
	settingsLorebookEntryByID   = lorebook.EntryByID
	settingsLorebookCount       = lorebook.Count
	settingsLorebookAdd         = lorebook.Add
	settingsLorebookUpdate      = lorebook.Modify
	settingsLorebookDeleteByID  = lorebook.DeleteByID
	settingsLorebookStaffLookup = staff.GetStaffGroupFresh

	settingsLorebookChancePresets = []int{100, 75, 50, 25, 10}
	settingsLorebookTimingPresets = []int{0, 2, 5, 10, 20, 50}
)

func settingsLorebookEntryOf(e lorebook.Entry) settingsListEntry {
	return settingsListEntry{
		ID:     e.ID,
		Text:   e.Title,
		Detail: strings.Join(e.Keys, ", "),
	}
}

// settingsLorebookHidden hides the Lorebook page in Staff Groups and fails closed on lookup error.
func settingsLorebookHidden(group *gotgbot.Chat) bool {
	if group == nil {
		return true
	}
	row, err := settingsLorebookStaffLookup(group.Id)
	return err != nil || row != nil
}

func settingsLorebookRead(ctx context.Context, chatID int64) ([]settingsListEntry, error) {
	book, err := settingsLorebookGetFresh(ctx, chatID)
	if err != nil {
		return nil, err
	}
	out := make([]settingsListEntry, 0, len(book.Entries))
	for _, e := range book.Entries {
		out = append(out, settingsLorebookEntryOf(e))
	}
	return out, nil
}

func settingsLorebookEntry(ctx context.Context, chatID, id int64) (*settingsListEntry, error) {
	e, err := settingsLorebookEntryByID(ctx, chatID, id)
	if err != nil || e == nil {
		return nil, err
	}
	entry := settingsLorebookEntryOf(*e)
	return &entry, nil
}

func settingsLorebookNormaliseTitle(raw string) string {
	collapsed := strings.Join(strings.Fields(memberReqStripBidi(raw)), " ")
	if norm, err := lorebook.Normalize(lorebook.Entry{
		Title:     collapsed,
		Content:   "ok",
		ChancePct: lorebook.MaxChancePct,
	}); err == nil {
		return norm.Title
	}
	return collapsed
}

func settingsLorebookPrompt(v settingsView, part string) []string {
	switch part {
	case "c":
		return []string{
			settingsText(v.Tr, "settings_lb_wait_content"),
		}
	case "k":
		return []string{
			settingsText(v.Tr, "settings_lb_wait_keys"),
			settingsText(v.Tr, "settings_lb_wait_keys_rules", i18n.TranslationParams{
				"max":    lorebook.MaxKeys,
				"min":    lorebook.MinKeyRunes,
				"keymax": lorebook.MaxKeyRunes,
			}),
		}
	case "s":
		return []string{
			settingsText(v.Tr, "settings_lb_wait_secondary"),
			settingsText(v.Tr, "settings_lb_wait_keys_rules", i18n.TranslationParams{
				"max":    lorebook.MaxKeys,
				"min":    lorebook.MinKeyRunes,
				"keymax": lorebook.MaxKeyRunes,
			}),
		}
	default:
		return []string{
			settingsText(v.Tr, "settings_lb_wait_title"),
			settingsText(v.Tr, "settings_lb_wait_title_rules", i18n.TranslationParams{"max": lorebook.MaxTitleRunes}),
		}
	}
}

func settingsLorebookExistsText(tr *i18n.Translator, title string) string {
	return settingsListEntryText(tr, "settings_lb_refuse_exists", "title", title)
}

func settingsLorebookCapText(tr *i18n.Translator) string {
	return settingsText(tr, "settings_lb_refuse_cap", i18n.TranslationParams{"max": lorebook.MaxEntries})
}

func settingsLorebookCheck(ctx context.Context, chatID int64, norm string, tr *i18n.Translator) (string, error) {
	if norm == "" {
		return settingsText(tr, "settings_entries_refuse_blank"), nil
	}
	if utf8.RuneCountInString(norm) > lorebook.MaxTitleRunes {
		return settingsText(tr, "settings_lb_refuse_title_long", i18n.TranslationParams{"max": lorebook.MaxTitleRunes}), nil
	}
	book, err := settingsLorebookGetFresh(ctx, chatID)
	if err != nil {
		return "", err
	}
	for _, e := range book.Entries {
		if strings.EqualFold(e.Title, norm) {
			return settingsLorebookExistsText(tr, norm), nil
		}
	}
	if len(book.Entries) >= lorebook.MaxEntries {
		return settingsLorebookCapText(tr), nil
	}
	return "", nil
}

func settingsLorebookCheckPlain(text string, tr *i18n.Translator) string {
	cleaned := strings.TrimSpace(memberReqStripBidi(text))
	if cleaned == "" {
		return settingsText(tr, "settings_entries_refuse_blank")
	}
	if utf8.RuneCountInString(cleaned) > lorebook.MaxContentRunes {
		return settingsText(tr, "settings_lb_refuse_content_long", i18n.TranslationParams{"max": lorebook.MaxContentRunes})
	}
	return ""
}

func settingsLorebookApplyPlain(ctx context.Context, chatID int64, norm, text string, by int64, tr *i18n.Translator) settingsListApplyResult {
	cleaned := strings.TrimSpace(memberReqStripBidi(text))
	res, err := settingsLorebookAdd(ctx, chatID, lorebook.Entry{
		Title:     norm,
		Content:   cleaned,
		ChancePct: lorebook.MaxChancePct,
		Enabled:   true,
	}, by)
	if err != nil {
		if errors.Is(err, lorebook.ErrLexicalViolation) {
			return settingsListApplyResult{Outcome: settingsListApplyTaken, Text: settingsText(tr, "settings_pf_refuse_lexical")}
		}
		if errors.Is(err, lorebook.ErrInvalidEntry) {
			return settingsListApplyResult{
				Outcome: settingsListApplyTaken,
				Text:    settingsText(tr, "settings_lb_refuse_content_long", i18n.TranslationParams{"max": lorebook.MaxContentRunes}),
			}
		}
		return settingsListApplyResult{Outcome: settingsListApplyFailed}
	}
	switch res {
	case lorebook.Added:
		return settingsListApplyResult{}
	case lorebook.Duplicate:
		return settingsListApplyResult{Outcome: settingsListApplyTaken, Text: settingsLorebookExistsText(tr, norm)}
	case lorebook.Full:
		return settingsListApplyResult{Outcome: settingsListApplyTaken, Text: settingsLorebookCapText(tr)}
	default:
		return settingsListApplyResult{Outcome: settingsListApplyFailed}
	}
}

func settingsLorebookRemove(ctx context.Context, chatID, id int64) settingsListRemoval {
	entry, err := settingsLorebookEntryByID(ctx, chatID, id)
	if err != nil {
		return settingsListRemoval{Outcome: settingsListRemoveFailed}
	}
	if entry == nil {
		return settingsListRemoval{Outcome: settingsListRemoveGone}
	}
	deleted, err := settingsLorebookDeleteByID(ctx, chatID, id)
	if err != nil {
		return settingsListRemoval{Outcome: settingsListRemoveFailed}
	}
	if !deleted {
		return settingsListRemoval{Outcome: settingsListRemoveGone}
	}
	return settingsListRemoval{Outcome: settingsListRemoved, Text: entry.Title}
}

func settingsLorebookAddGate(p *settingsPress) *settingsScreen {
	return settingsListCapGate(p, settingsPageLorebook, settingsLorebookCount, lorebook.MaxEntries, settingsLorebookCapText)
}

// settingsLorebookClipHTML strips bidi controls and HTML-escapes text rune by rune so the
// escaped UTF-16 length stays within maxUTF16 (leaving room for a trailing ellipsis when clipped)
// and an HTML entity is never split across the cut.
func settingsLorebookClipHTML(text string, maxUTF16 int) string {
	clean := strings.TrimSpace(memberReqStripBidi(text))
	if maxUTF16 <= 0 {
		return ""
	}
	var out strings.Builder
	used := 0
	for i, r := range clean {
		esc := html.EscapeString(string(r))
		u := len(utf16.Encode([]rune(esc)))
		// Reserve 1 UTF-16 unit for "…" if more runes follow.
		if used+u > maxUTF16 || (used+u == maxUTF16 && i+utf8.RuneLen(r) < len(clean)) {
			out.WriteString(settingsHubEllipsis)
			break
		}
		out.WriteString(esc)
		used += u
	}
	return out.String()
}

func settingsLorebookSpliceHTML(tr *i18n.Translator, key, param, htmlValue string) string {
	raw := settingsText(tr, key, i18n.TranslationParams{param: settingsListEntryToken})
	return lockdownSplice(raw, settingsListEntryToken, htmlValue)
}

func settingsLorebookLogicWord(tr *i18n.Translator, logic int) string {
	switch logic {
	case lorebook.LogicAll:
		return settingsText(tr, "settings_lb_logic_all")
	case lorebook.LogicNotAny:
		return settingsText(tr, "settings_lb_logic_notany")
	default:
		return settingsText(tr, "settings_lb_logic_any")
	}
}

func settingsLorebookStateWord(tr *i18n.Translator, on bool) string {
	if on {
		return settingsText(tr, "settings_lb_yes")
	}
	return settingsText(tr, "settings_lb_no")
}

func settingsLorebookNextCycle(cur int, presets []int) int {
	for i, v := range presets {
		if v == cur {
			return presets[(i+1)%len(presets)]
		}
	}
	return presets[0]
}

func settingsLorebookNextBool(cur bool) string {
	if cur {
		return "0"
	}
	return "1"
}

func settingsLorebookFormatKeys(tr *i18n.Translator, keys []string) string {
	if len(keys) == 0 {
		return settingsText(tr, "settings_lb_no_keys")
	}
	return "<code>" + settingsLorebookClipHTML(strings.Join(keys, ", "), settingsLorebookKeysMaxUTF16) + "</code>"
}

// renderSettingsLorebookEntry draws the entry configuration screen (rows [2 2 2 2 2 2]). Pure.
func renderSettingsLorebookEntry(v settingsView, e lorebook.Entry, listPage int, notice string) settingsScreen {
	if listPage < 1 {
		listPage = 1
	}
	idStr := strconv.FormatInt(e.ID, 10)
	logicWord := settingsLorebookLogicWord(v.Tr, e.Logic)
	body := []string{
		settingsListEntryText(v.Tr, "settings_lb_title_line", "title", e.Title),
		settingsLorebookSpliceHTML(v.Tr, "settings_lb_entry_content", "text", settingsLorebookClipHTML(e.Content, settingsLorebookContentMaxUTF16)),
		"",
		settingsLorebookSpliceHTML(v.Tr, "settings_lb_entry_keys", "keys", settingsLorebookFormatKeys(v.Tr, e.Keys)),
		settingsLorebookSpliceHTML(v.Tr, "settings_lb_entry_secondary", "keys", settingsLorebookFormatKeys(v.Tr, e.SecondaryKeys)),
		settingsText(v.Tr, "settings_lb_entry_logic", i18n.TranslationParams{"logic": logicWord}),
		settingsText(v.Tr, "settings_lb_entry_always", i18n.TranslationParams{"state": settingsLorebookStateWord(v.Tr, e.Always)}),
		settingsText(v.Tr, "settings_lb_entry_chance", i18n.TranslationParams{"n": e.ChancePct}),
		settingsText(v.Tr, "settings_lb_entry_sticky", i18n.TranslationParams{"n": e.Sticky}),
		settingsText(v.Tr, "settings_lb_entry_cooldown", i18n.TranslationParams{"n": e.Cooldown}),
		settingsText(v.Tr, "settings_lb_entry_delay", i18n.TranslationParams{"n": e.Delay}),
		settingsText(v.Tr, "settings_lb_entry_enabled", i18n.TranslationParams{"state": settingsLorebookStateWord(v.Tr, e.Enabled)}),
	}

	k := newSettingsKeyboard(v)
	nextLogic := settingsLorebookNextCycle(e.Logic, []int{lorebook.LogicAny, lorebook.LogicAll, lorebook.LogicNotAny})
	nextChance := settingsLorebookNextCycle(e.ChancePct, settingsLorebookChancePresets)
	nextSticky := settingsLorebookNextCycle(e.Sticky, settingsLorebookTimingPresets)
	nextCool := settingsLorebookNextCycle(e.Cooldown, settingsLorebookTimingPresets)
	nextDelay := settingsLorebookNextCycle(e.Delay, settingsLorebookTimingPresets)

	addPair := func(l1 string, f1 map[string]string, l2 string, f2 map[string]string) {
		var row []gotgbot.InlineKeyboardButton
		if b, ok := k.button(l1, f1); ok {
			row = append(row, b)
		}
		if b, ok := k.button(l2, f2); ok {
			row = append(row, b)
		}
		k.row(row...)
	}

	addPair(
		settingsText(v.Tr, "settings_btn_lb_keys"), map[string]string{"a": settingsLorebookActKeys, "r": idStr, "t": "k"},
		settingsText(v.Tr, "settings_btn_lb_secondary"), map[string]string{"a": settingsLorebookActKeys, "r": idStr, "t": "s"},
	)
	addPair(
		settingsText(v.Tr, "settings_btn_lb_logic", i18n.TranslationParams{"logic": logicWord}),
		map[string]string{"a": settingsLorebookActSet, "r": idStr, "t": "lg", "v": strconv.Itoa(nextLogic)},
		settingsStateIcon(e.Always)+" "+settingsText(v.Tr, "settings_btn_lb_always"),
		map[string]string{"a": settingsLorebookActSet, "r": idStr, "t": "al", "v": settingsLorebookNextBool(e.Always)},
	)
	addPair(
		settingsText(v.Tr, "settings_btn_lb_chance", i18n.TranslationParams{"n": e.ChancePct}),
		map[string]string{"a": settingsLorebookActSet, "r": idStr, "t": "ch", "v": strconv.Itoa(nextChance)},
		settingsText(v.Tr, "settings_btn_lb_sticky", i18n.TranslationParams{"n": e.Sticky}),
		map[string]string{"a": settingsLorebookActSet, "r": idStr, "t": "sk", "v": strconv.Itoa(nextSticky)},
	)
	addPair(
		settingsText(v.Tr, "settings_btn_lb_cooldown", i18n.TranslationParams{"n": e.Cooldown}),
		map[string]string{"a": settingsLorebookActSet, "r": idStr, "t": "cd", "v": strconv.Itoa(nextCool)},
		settingsText(v.Tr, "settings_btn_lb_delay", i18n.TranslationParams{"n": e.Delay}),
		map[string]string{"a": settingsLorebookActSet, "r": idStr, "t": "dl", "v": strconv.Itoa(nextDelay)},
	)
	addPair(
		settingsStateIcon(e.Enabled)+" "+settingsText(v.Tr, "settings_btn_lb_enabled"),
		map[string]string{"a": settingsLorebookActSet, "r": idStr, "t": "en", "v": settingsLorebookNextBool(e.Enabled)},
		settingsText(v.Tr, "settings_btn_lb_delete"),
		map[string]string{"a": settingsLorebookActAsk, "r": idStr, "v": strconv.Itoa(listPage)},
	)
	k.navRowBack(false, map[string]string{"a": settingsLorebookActPager, "v": strconv.Itoa(listPage)})
	return k.screen(settingsCompose(v, "settings_page_lorebook", body, notice, false))
}

func renderSettingsLorebookKeyPrompt(v settingsView, e lorebook.Entry, part string, until time.Time, replaced bool) settingsScreen {
	body := []string{settingsListEntryText(v.Tr, "settings_lb_title_line", "title", e.Title), ""}
	body = append(body, settingsLorebookPrompt(v, part)...)
	body = append(body, "", settingsText(v.Tr, "settings_edit_wait_footer", i18n.TranslationParams{
		"time": formatChatTime(until, chatClockOf(v.GroupID), "15:04"),
	}))
	if replaced {
		body = append(body, "", settingsText(v.Tr, "settings_edit_replaced_note"))
	}
	k := newSettingsKeyboard(v)
	if cancel, ok := k.button(settingsText(v.Tr, "settings_btn_edit_cancel"), map[string]string{"a": settingsLorebookActCancel, "t": part}); ok {
		k.row(cancel)
	}
	return k.screen(settingsCompose(v, "settings_page_lorebook", body, "", false))
}

func settingsLorebookEntryPage(ctx context.Context, chatID, id int64) (int, error) {
	entries, err := settingsLorebookRead(ctx, chatID)
	if err != nil {
		return 1, err
	}
	entries = settingsListSort(entries)
	if i := slices.IndexFunc(entries, func(e settingsListEntry) bool { return e.ID == id }); i >= 0 {
		return i/settingsListPageSize + 1, nil
	}
	return 1, nil
}

func settingsLorebookValidSet(t, v string) bool {
	switch t {
	case "lg":
		return v == "0" || v == "1" || v == "2"
	case "al", "en":
		return v == "0" || v == "1"
	case "ch":
		return v == "100" || v == "75" || v == "50" || v == "25" || v == "10"
	case "sk", "cd", "dl":
		return v == "0" || v == "2" || v == "5" || v == "10" || v == "20" || v == "50"
	default:
		return false
	}
}

func settingsLorebookApplySet(e *lorebook.Entry, t, v string) bool {
	n, err := strconv.Atoi(v)
	if err != nil {
		return false
	}
	switch t {
	case "lg":
		e.Logic = n
	case "al":
		e.Always = n == 1
	case "en":
		e.Enabled = n == 1
	case "ch":
		e.ChancePct = n
	case "sk":
		e.Sticky = n
	case "cd":
		e.Cooldown = n
	case "dl":
		e.Delay = n
	default:
		return false
	}
	return true
}

func settingsLorebookDrawGone(p *settingsPress, page int) *settingsScreen {
	if page < 1 {
		page = 1
	}
	screen, err := settingsListDraw(p, settingsLorebookDef(), page, settingsNoticeWarn(settingsText(p.tr, "settings_entries_already_removed")))
	return settingsListShow(p, settingsLorebookDef(), screen, err)
}

func settingsLorebookOpenEntryScreen(p *settingsPress, id int64, hintPage int, notice string) *settingsScreen {
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	entry, err := settingsLorebookEntryByID(ctx, p.group.Id, id)
	if err != nil {
		log.Warnf("[Settings] lorebook entry %d of chat %d could not be read", id, p.group.Id)
		p.cannotOpen()
		return nil
	}
	if entry == nil {
		return settingsLorebookDrawGone(p, hintPage)
	}
	page, err := settingsLorebookEntryPage(ctx, p.group.Id, id)
	if err != nil {
		log.Warnf("[Settings] lorebook list of chat %d could not be read", p.group.Id)
		p.cannotOpen()
		return nil
	}
	screen := renderSettingsLorebookEntry(p.view(), *entry, page, notice)
	return &screen
}

func settingsLorebookRunEntry(p *settingsPress) *settingsScreen {
	id, _ := settingsListParseID(p.fields["r"])
	page, _ := settingsListPageField(p.fields)
	return settingsLorebookOpenEntryScreen(p, id, page, "")
}

func settingsLorebookRunSet(p *settingsPress) *settingsScreen {
	id, _ := settingsListParseID(p.fields["r"])
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	entry, err := settingsLorebookEntryByID(ctx, p.group.Id, id)
	if err != nil {
		log.Warnf("[Settings] lorebook entry %d of chat %d could not be read", id, p.group.Id)
		p.cannotOpen()
		return nil
	}
	if entry == nil {
		p.answer("", false)
		return settingsLorebookDrawGone(p, 1)
	}
	updated := *entry
	if !settingsLorebookApplySet(&updated, p.fields["t"], p.fields["v"]) {
		p.answer(settingsText(p.tr, "common_callback_invalid_request"), true)
		return nil
	}
	// The change is applied to the row as it is stored now, inside the repository's locked transaction, so a
	// second admin's change to another field is kept.
	saved, err := settingsLorebookUpdate(ctx, p.group.Id, id, p.query.From.Id, func(cur *lorebook.Entry) bool {
		return settingsLorebookApplySet(cur, p.fields["t"], p.fields["v"])
	})
	if err != nil {
		log.Warnf("[Settings] updating lorebook entry %d of chat %d failed", id, p.group.Id)
		p.answer("", false)
		return settingsLorebookOpenEntryScreen(p, id, 1, settingsNoticeWarn(settingsText(p.tr, "common_settings_save_failed")))
	}
	if !saved {
		p.answer("", false)
		return settingsLorebookDrawGone(p, 1)
	}
	p.answer("", false)
	return settingsLorebookOpenEntryScreen(p, id, 1, "")
}

func settingsLorebookRunKeys(p *settingsPress) *settingsScreen {
	id, _ := settingsListParseID(p.fields["r"])
	part := p.fields["t"]
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	entry, err := settingsLorebookEntryByID(ctx, p.group.Id, id)
	if err != nil {
		log.Warnf("[Settings] lorebook entry %d of chat %d could not be read", id, p.group.Id)
		p.cannotOpen()
		return nil
	}
	if entry == nil {
		p.answer("", false)
		return settingsLorebookDrawGone(p, 1)
	}
	nonce, err := newSettingsInputNonce()
	if err != nil {
		log.Errorf("[Settings] no nonce for a lorebook key wait in chat %d", p.group.Id)
		p.answer(settingsText(p.tr, "settings_entries_add_unavailable"), true)
		return nil
	}
	until := time.Now().Add(settingsInputTTL)
	previous, err := settingsInputSetEntry(ctx, p.query.From.Id, settingsInputWait{
		GroupID:     p.group.Id,
		Page:        settingsPageLorebook,
		Part:        part,
		PromptMsgID: p.query.Message.GetMessageId(),
		Nonce:       nonce,
		ExpiresAt:   until,
		EntryID:     id,
	})
	if err != nil {
		if !errors.Is(err, errSettingsInputUnavailable) {
			log.Warnf("[Settings] the key wait of user %d for chat %d could not be written: %s", p.query.From.Id, p.group.Id, chatRedisErrClass(err))
		}
		p.answer(settingsText(p.tr, "settings_entries_add_unavailable"), true)
		return nil
	}
	screen := renderSettingsLorebookKeyPrompt(p.view(), *entry, part, until,
		settingsEditWaitReplaced(previous, p.group.Id, settingsPageLorebook, part))
	return &screen
}

func settingsLorebookParseKeys(raw string, tr *i18n.Translator) ([]string, string) {
	cleaned := strings.TrimSpace(memberReqStripBidi(raw))
	if cleaned == "" {
		return nil, settingsText(tr, "settings_entries_refuse_blank")
	}
	if cleaned == "-" {
		return nil, ""
	}
	var keys []string
	seen := make(map[string]struct{})
	for _, seg := range strings.Split(cleaned, ",") {
		k := strings.Join(strings.Fields(seg), " ")
		if k == "" {
			continue
		}
		rc := utf8.RuneCountInString(k)
		if rc < lorebook.MinKeyRunes {
			return nil, settingsText(tr, "settings_lb_refuse_key_short", i18n.TranslationParams{"min": lorebook.MinKeyRunes})
		}
		if rc > lorebook.MaxKeyRunes {
			return nil, settingsText(tr, "settings_lb_refuse_key_long", i18n.TranslationParams{"max": lorebook.MaxKeyRunes})
		}
		lower := strings.ToLower(k)
		if _, dup := seen[lower]; dup {
			continue
		}
		seen[lower] = struct{}{}
		keys = append(keys, lower)
	}
	if len(keys) == 0 {
		return nil, settingsText(tr, "settings_entries_refuse_blank")
	}
	if len(keys) > lorebook.MaxKeys {
		return nil, settingsText(tr, "settings_lb_refuse_keys_many", i18n.TranslationParams{"max": lorebook.MaxKeys})
	}
	return keys, ""
}

func settingsLorebookTyped(r *settingsInputReply, part settingsListPart) {
	if part.Code == settingsSlangPart {
		settingsSlangTyped(r)
		return
	}
	if (part.Code != "k" && part.Code != "s") || r.wait.EntryID <= 0 {
		r.end("settings_check_failed")
		return
	}
	if r.msg.Text == "" {
		r.refuse(r.text("settings_edit_refuse_need_text"))
		return
	}
	keys, refusal := settingsLorebookParseKeys(r.msg.Text, r.tr)
	if refusal != "" {
		r.refuse(refusal)
		return
	}
	probe := lorebook.Entry{Title: "ok", Content: "ok", ChancePct: lorebook.MaxChancePct}
	if part.Code == "s" {
		probe.SecondaryKeys = keys
	} else {
		probe.Keys = keys
	}
	norm, err := lorebook.Normalize(probe)
	if errors.Is(err, lorebook.ErrLexicalViolation) {
		r.refuse(r.text("settings_pf_refuse_lexical"))
		return
	}
	if err != nil {
		r.refuse(r.text("settings_lb_refuse_key_long", i18n.TranslationParams{"max": lorebook.MaxKeyRunes}))
		return
	}
	if part.Code == "s" {
		keys = norm.SecondaryKeys
	} else {
		keys = norm.Keys
	}

	claim, claimed := r.claimWait()
	if !claimed {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	entry, err := settingsLorebookEntryByID(ctx, r.wait.GroupID, r.wait.EntryID)
	if err != nil {
		log.Warnf("[Settings] lorebook entry %d of chat %d could not be read", r.wait.EntryID, r.wait.GroupID)
		r.releaseWait(claim)
		r.refuse(r.text("common_settings_save_failed"))
		return
	}
	if entry == nil {
		r.finishWait(claim)
		r.plain(r.endText(r.text("settings_entries_already_removed")))
		return
	}
	updated := *entry
	noticeKey := "settings_lb_keys_saved"
	if part.Code == "s" {
		updated.SecondaryKeys = keys
		noticeKey = "settings_lb_secondary_saved"
	} else {
		updated.Keys = keys
	}
	saved, err := settingsLorebookUpdate(ctx, r.wait.GroupID, r.wait.EntryID, r.user.Id, func(cur *lorebook.Entry) bool {
		if part.Code == "s" {
			cur.SecondaryKeys = keys
		} else {
			cur.Keys = keys
		}
		return true
	})
	if err != nil {
		log.Errorf("[Settings] updating lorebook entry %d (%s) of chat %d failed for user %d",
			r.wait.EntryID, part.Code, r.wait.GroupID, r.user.Id)
		r.releaseWait(claim)
		r.refuse(r.text("common_settings_save_failed"))
		return
	}
	if !saved {
		r.finishWait(claim)
		r.plain(r.endText(r.text("settings_entries_already_removed")))
		return
	}
	r.finishWait(claim)
	log.Infof("[Settings] user %d updated lorebook entry %d (%s) in chat %d", r.user.Id, r.wait.EntryID, part.Code, r.wait.GroupID)

	fresh, err := settingsLorebookEntryByID(ctx, r.wait.GroupID, r.wait.EntryID)
	page, pageErr := settingsLorebookEntryPage(ctx, r.wait.GroupID, r.wait.EntryID)
	notice := settingsNoticeOK(settingsListEntryText(r.tr, noticeKey, "title", updated.Title))
	if err != nil || fresh == nil || pageErr != nil {
		r.sendSavedList(settingsLorebookDef(), updated.Title, notice)
		r.closePrompt()
		return
	}
	screen := renderSettingsLorebookEntry(r.view(), *fresh, page, notice)
	r.send(screen.Text, &screen.Keyboard, false)
	r.closePrompt()
}

func settingsLorebookActions() map[string]settingsPageAction {
	actions := map[string]settingsPageAction{
		settingsLorebookActEntry: {
			Fields: []string{"r", "v"},
			Right:  settingsRightAdmin,
			Validate: func(fields map[string]string) bool {
				_, idOK := settingsListParseID(fields["r"])
				_, pageOK := settingsListPageField(fields)
				return settingsListPrivateField(fields) && idOK && pageOK
			},
			Run: settingsLorebookRunEntry,
		},
		settingsLorebookActSet: {
			Fields: []string{"r", "t", "v"},
			Right:  settingsRightChangeInfo,
			Validate: func(fields map[string]string) bool {
				_, idOK := settingsListParseID(fields["r"])
				return settingsListPrivateField(fields) && idOK && settingsLorebookValidSet(fields["t"], fields["v"])
			},
			Run: settingsLorebookRunSet,
		},
		settingsLorebookActKeys: {
			Fields: []string{"r", "t"},
			Right:  settingsRightChangeInfo,
			Validate: func(fields map[string]string) bool {
				_, idOK := settingsListParseID(fields["r"])
				t := fields["t"]
				return settingsListPrivateField(fields) && idOK && (t == "k" || t == "s")
			},
			Run: settingsLorebookRunKeys,
		},
	}
	for code, action := range settingsSlangActions() {
		actions[code] = action
	}
	return actions
}

func settingsLorebookDef() settingsListDef {
	return settingsListDef{
		Key:            settingsPageLorebook,
		Order:          92,
		Icon:           "📚",
		TitleKey:       "settings_page_lorebook",
		OffMain:        true,
		LineMax:        settingsLorebookLineMax,
		DetailSep:      " · ",
		DetailEmptyKey: "settings_lb_no_keys",
		BackFields:     map[string]string{"a": settingsActPresencePersonality},
		PagerCode:      settingsLorebookActPager,
		AskCode:        settingsLorebookActAsk,
		YesCode:        settingsLorebookActYes,
		EntryCode:      settingsLorebookActEntry,
		Right:          settingsRightChangeInfo,
		CountMax:       lorebook.MaxEntries,
		Hidden:         settingsLorebookHidden,
		Remove:         settingsLorebookRemove,
		DeleteAskKey:   "settings_lb_delete_ask",
		RemovedKey:     "settings_lb_removed",
		Read:           settingsLorebookRead,
		Entry:          settingsLorebookEntry,
		Count:          settingsLorebookCount,
		EntryParam:     "title",
		IntroKey:       "settings_lb_intro",
		CountKey:       "settings_lb_count",
		EmptyKey:       "settings_lb_empty",
		AddCode:        settingsLorebookActAdd,
		CancelCode:     settingsLorebookActCancel,
		AddKey:         "settings_btn_lb_add",
		AddRowExtra:    settingsLorebookKnowledgeButton,
		Prompt:         settingsLorebookPrompt,
		Typed:          settingsLorebookTyped,
		Actions:        settingsLorebookActions(),
		Link: &settingsListLink{
			Code: settingsLorebookActSlang, LabelKey: "settings_btn_lb_slang",
			Count: func(ctx context.Context, chatID int64) (int, error) { return settingsSlangCount(ctx, chatID) },
		},
		AddGate: settingsLorebookAddGate,
		TwoStep: &settingsListTwoStep{
			Normalise:  settingsLorebookNormaliseTitle,
			Check:      settingsLorebookCheck,
			CheckPlain: settingsLorebookCheckPlain,
			ApplyPlain: settingsLorebookApplyPlain,
			KeyLineKey: "settings_lb_title_line",
			SavedKey:   "settings_lb_saved",
		},
	}
}

// settingsLorebookKnowledgeButton is the Knowledge page's door on the Lorebook page's Add
// row (Phase 50, P50-07): one button opening page kb (OffMain, opened like the Personality
// page's Lorebook button).
func settingsLorebookKnowledgeButton(k *settingsKeyboard, _ []settingsListEntry) []gotgbot.InlineKeyboardButton {
	button, ok := k.button(settingsText(k.view.Tr, "settings_btn_lb_knowledge"), map[string]string{
		"a": settingsActOpen, "p": settingsPageKnowledge,
	})
	if !ok {
		return nil
	}
	return []gotgbot.InlineKeyboardButton{button}
}

func init() {
	registerSettingsList(settingsLorebookDef())
}
