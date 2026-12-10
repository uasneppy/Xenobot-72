package modules

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"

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

	// settingsLorebookAct* are the Lorebook list screen's action codes (verified collision-free).
	settingsLorebookActPager  = "ug"
	settingsLorebookActAsk    = "ux"
	settingsLorebookActYes    = "ud"
	settingsLorebookActAdd    = "un"
	settingsLorebookActCancel = "uc"
)

// Seams swapped in tests to inject failures or inspect calls without mocking SQL directly.
var (
	settingsLorebookGetFresh    = lorebook.GetFresh
	settingsLorebookEntryByID   = lorebook.EntryByID
	settingsLorebookCount       = lorebook.Count
	settingsLorebookAdd         = lorebook.Add
	settingsLorebookDeleteByID  = lorebook.DeleteByID
	settingsLorebookStaffLookup = staff.GetStaffGroupFresh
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
	if part == "c" {
		return []string{
			settingsText(v.Tr, "settings_lb_wait_content"),
		}
	}
	return []string{
		settingsText(v.Tr, "settings_lb_wait_title"),
		settingsText(v.Tr, "settings_lb_wait_title_rules", i18n.TranslationParams{"max": lorebook.MaxTitleRunes}),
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
		Prompt:         settingsLorebookPrompt,
		AddGate:        settingsLorebookAddGate,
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

func init() {
	registerSettingsList(settingsLorebookDef())
}
