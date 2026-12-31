package modules

import (
	"context"
	"strings"

	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/trustedlinks"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/trustedlink"
)

// The Trusted links page of the settings menu (page tl) is a table of the list engine (settings_list.go). It lists
// the websites and Telegram chats whose links pass the url lock and the newcomers' No links rule, adds one from one
// typed message and deletes one behind the engine's two-tap card. It is opened from the Newcomers page (the Locks
// page has no row left), is private-only and every write needs the right to restrict members.

const (
	// settingsPageTrusted is the p value of the Trusted links page.
	settingsPageTrusted = "tl"
	// settingsActTrustedPager, Ask, Yes, Add and Cancel are the page's action codes.
	settingsActTrustedPager  = "tq"
	settingsActTrustedAsk    = "tx"
	settingsActTrustedYes    = "ty"
	settingsActTrustedAdd    = "ta"
	settingsActTrustedCancel = "tc"
)

// The reads of the page, variables only so a test can count or fail them.
var (
	settingsTrustedRead  = settingsListReader(trustedlinks.List, settingsTrustedEntryOf)
	settingsTrustedEntry = settingsListEntryReader(trustedlinks.GetEntry, settingsTrustedEntryOf)
	settingsTrustedCount = settingsListCounter(trustedlinks.Count)
)

func settingsTrustedEntryOf(row models.ChatTrustedLink) settingsListEntry {
	return settingsListEntry{ID: row.ID, Text: row.Entry}
}

// applyTrustedLinkRemoveByID deletes one trusted link of the chat by its row ID.
func applyTrustedLinkRemoveByID(ctx context.Context, chatID, id int64) settingsListRemoval {
	row, err := trustedlinks.RemoveByID(ctx, chatID, id)
	switch {
	case err != nil:
		log.WithField("chat_id", chatID).Warnf("[TrustedLinks] a link could not be removed: %s", escalationErrClass(err))
		return settingsListRemoval{Outcome: settingsListRemoveFailed}
	case row == nil:
		return settingsListRemoval{Outcome: settingsListRemoveGone}
	}
	return settingsListRemoval{Outcome: settingsListRemoved, Text: row.Entry}
}

// settingsTrustedCapText is the refusal at the cap.
func settingsTrustedCapText(tr *i18n.Translator) string {
	return settingsText(tr, "settings_tlk_refuse_cap", i18n.TranslationParams{"max": trustedlinks.MaxEntries})
}

func settingsTrustedAddGate(p *settingsPress) *settingsScreen {
	return settingsListCapGate(p, settingsPageTrusted, settingsTrustedCount, trustedlinks.MaxEntries, settingsTrustedCapText)
}

func settingsTrustedPrompt(v settingsView, _ string) []string {
	return []string{settingsText(v.Tr, "settings_tlk_wait"), settingsText(v.Tr, "settings_tlk_wait_rules")}
}

// settingsTrustedTyped is the door's handler of a typed reply: one website or Telegram chat. A refusal keeps the
// wait with the reason.
func settingsTrustedTyped(r *settingsInputReply, _ settingsListPart) {
	fields := strings.Fields(r.msg.GetText())
	switch {
	case len(fields) == 0:
		r.refuse(r.text("settings_edit_refuse_need_text"))
		return
	case len(fields) > 1:
		r.refuse(r.text("settings_tlk_refuse_one"))
		return
	}
	entry, ok := trustedlink.Normalize(fields[0])
	if !ok {
		r.refuse(r.text("settings_tlk_refuse_bad"))
		return
	}
	claim, claimed := r.claimWait()
	if !claimed {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	result, err := trustedlinks.Add(ctx, r.wait.GroupID, entry, r.user.Id)
	if err != nil || result != trustedlinks.Added {
		r.releaseWait(claim)
		switch {
		case err != nil:
			log.WithField("chat_id", r.wait.GroupID).Warnf("[TrustedLinks] a link could not be stored: %s", escalationErrClass(err))
			r.keep("common_settings_save_failed")
		case result == trustedlinks.Duplicate:
			r.refuse(settingsListEntryText(r.tr, "settings_tlk_refuse_exists", "entry", entry))
		default:
			r.refuse(settingsTrustedCapText(r.tr))
		}
		return
	}
	r.finishWait(claim)
	log.Infof("[Settings] user %d added a trusted link to chat %d", r.user.Id, r.wait.GroupID)
	notice := settingsNoticeOK(settingsListEntryText(r.tr, "settings_tlk_saved", "entry", entry))
	if settingsInputIsAlbum(r.msg) {
		notice += "\n" + settingsText(r.tr, "settings_edit_album_cut")
	}
	r.sendSavedList(*r.list, entry, notice)
	r.closePrompt()
}

// settingsTrustedOpenRow is the Newcomers page's door to the page.
func settingsTrustedOpenRow(k *settingsKeyboard) {
	if button, ok := k.button(settingsText(k.view.Tr, "settings_btn_nc_trusted"), map[string]string{
		"a": settingsActOpen, "p": settingsPageTrusted,
	}); ok {
		k.row(button)
	}
}

func settingsTrustedDef() settingsListDef {
	return settingsListDef{
		Key:          settingsPageTrusted,
		Order:        95,
		Icon:         "🔗",
		TitleKey:     "settings_page_trusted",
		OffMain:      true,
		LineMax:      60,
		BackFields:   map[string]string{"a": settingsActOpen, "p": settingsPageNewcomers},
		PagerCode:    settingsActTrustedPager,
		AskCode:      settingsActTrustedAsk,
		YesCode:      settingsActTrustedYes,
		Right:        settingsRightRestrict,
		CountMax:     trustedlinks.MaxEntries,
		Remove:       applyTrustedLinkRemoveByID,
		DeleteAskKey: "settings_tlk_delete_ask",
		RemovedKey:   "settings_tlk_removed",
		EntryParam:   "entry",
		Read: func(ctx context.Context, chatID int64) ([]settingsListEntry, error) {
			return settingsTrustedRead(ctx, chatID)
		},
		Entry: func(ctx context.Context, chatID, id int64) (*settingsListEntry, error) {
			return settingsTrustedEntry(ctx, chatID, id)
		},
		Count:      func(ctx context.Context, chatID int64) (int, error) { return settingsTrustedCount(ctx, chatID) },
		IntroKey:   "settings_tlk_intro",
		CountKey:   "settings_tlk_count",
		EmptyKey:   "settings_tlk_empty",
		AddCode:    settingsActTrustedAdd,
		CancelCode: settingsActTrustedCancel,
		AddKey:     "settings_btn_tlk_add",
		Prompt:     settingsTrustedPrompt,
		AddGate:    settingsTrustedAddGate,
		Typed:      settingsTrustedTyped,
	}
}

func init() {
	registerSettingsList(settingsTrustedDef())
}
