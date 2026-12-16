package modules

import (
	"context"
	"strconv"
	"strings"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/staff"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
)

// The Blocked Sources view of the /staff panel: the Staff Group's forward blocklist, one page at a
// time, read fresh on every press. It only reads; the list changes through /addfwdblock,
// /rmfwdblock and the settings page. Source titles are for the Staff Group's administrators, so the
// view opens for an administrator only, the same reader /fwdblocklist allows.

// staffFwdBlockPageSize is how many sources one page of the Blocked Sources view shows.
const staffFwdBlockPageSize = 20

// staffFwdBlockSeams are the reads the Blocked Sources view makes, a variable so a test can make one
// fail or answer without a database. IsAdmin is the cached administrator check the forward block
// commands use.
type staffFwdBlockSeams struct {
	List    func(ctx context.Context, staffChatID int64) ([]models.StaffForwardBlock, error)
	Rules   func(ctx context.Context, staffChatID int64) (string, error)
	IsAdmin func(b *gotgbot.Bot, chatID, userID int64) bool
}

var staffFwdBlockReads = staffFwdBlockSeams{
	List: staff.ListForwardBlocksFresh,
	Rules: func(ctx context.Context, staffChatID int64) (string, error) {
		rules, err := staff.GetForwardBlockRulesFresh(ctx, staffChatID)
		if err != nil {
			return "", err
		}
		return rules.Action, nil
	},
	IsAdmin: chat_status.IsUserAdmin,
}

// staffFwdBlockButton builds the Blocked Sources button of the /staff panel. ok is false when the
// data does not fit Telegram's 64 bytes.
func staffFwdBlockButton(tr *i18n.Translator) (gotgbot.InlineKeyboardButton, bool) {
	label, _ := tr.GetString("staff_panel_fwdblock_button")
	return staffHistoryButton(label, map[string]string{"a": staffActFwdBlocks, "o": "0"})
}

// renderStaffFwdBlocks builds one page of the Blocked Sources view, starting at offset: the header
// with the list's action, one line per source (the ID in code, then the escaped title), and the
// hint on how to change the list. The keyboard is Prev and Next when there are other pages, then
// Back to the panel. offset is clamped into range. It is pure: no I/O.
func renderStaffFwdBlocks(
	tr *i18n.Translator,
	rows []models.StaffForwardBlock,
	action string,
	offset int,
) (string, gotgbot.InlineKeyboardMarkup) {
	title, _ := tr.GetString("staff_panel_fwdblock_button")
	head := "<b>" + title + "</b>"

	if len(rows) == 0 {
		offset = 0
	} else {
		offset = min(max(offset, 0), (len(rows)-1)/staffFwdBlockPageSize*staffFwdBlockPageSize)
	}

	var text string
	if len(rows) == 0 {
		text = head + "\n\n" + settingsText(tr, "staff_fwdblock_list_empty")
	} else {
		end := min(offset+staffFwdBlockPageSize, len(rows))
		lines := make([]string, 0, end-offset+4)
		lines = append(lines, head, "",
			settingsText(tr, "staff_fwdblock_list_header", i18n.TranslationParams{"action": settingsBlacklistActionWord(tr, action)}))
		for _, row := range rows[offset:end] {
			line := "• <code>" + strconv.FormatInt(row.SourceChatID, 10) + "</code>"
			if label := settingsListLabel(row.SourceTitle, forwardBlockTitleMaxRunes); label != "" {
				line += " " + label
			}
			lines = append(lines, line)
		}
		lines = append(lines, "", settingsText(tr, "staff_fwdblock_panel_hint", i18n.TranslationParams{
			"from":  offset + 1,
			"to":    end,
			"total": len(rows),
		}))
		text = strings.Join(lines, "\n")
	}

	var keyboard gotgbot.InlineKeyboardMarkup
	var paging []gotgbot.InlineKeyboardButton
	if offset > 0 {
		label, _ := tr.GetString("staff_panel_prev")
		prev := max(0, offset-staffFwdBlockPageSize)
		if button, ok := staffHistoryButton(label, map[string]string{"a": staffActFwdBlocks, "o": strconv.Itoa(prev)}); ok {
			paging = append(paging, button)
		}
	}
	if offset+staffFwdBlockPageSize < len(rows) {
		label, _ := tr.GetString("staff_panel_next")
		next := offset + staffFwdBlockPageSize
		if button, ok := staffHistoryButton(label, map[string]string{"a": staffActFwdBlocks, "o": strconv.Itoa(next)}); ok {
			paging = append(paging, button)
		}
	}
	if len(paging) > 0 {
		keyboard.InlineKeyboard = append(keyboard.InlineKeyboard, paging)
	}
	backLabel, _ := tr.GetString("staff_history_back")
	if back, ok := staffHistoryButton(backLabel, map[string]string{"a": staffActRefresh, "p": "0"}); ok {
		keyboard.InlineKeyboard = append(keyboard.InlineKeyboard, []gotgbot.InlineKeyboardButton{back})
	}
	return text, keyboard
}

// staffFwdBlockList handles the Blocked Sources, Prev and Next buttons: it edits the message the
// button sits on into the page of the blocklist that starts at fields["o"]. The chat must be a Staff
// Group (staffHistoryGate, which also checks the presser is a member) and the presser one of its
// administrators. Only that Staff Group's list is read. The press is answered exactly once.
func (moduleStruct) staffFwdBlockList(
	b *gotgbot.Bot,
	query *gotgbot.CallbackQuery,
	tr *i18n.Translator,
	fields map[string]string,
) error {
	offset, ok := parseStaffHistoryOffset(fields)
	if !ok {
		text, _ := tr.GetString("staff_cb_expired")
		answerStaffCallback(b, query, text, false)
		return ext.EndGroups
	}

	chat, ok := staffHistoryGate(b, query, tr)
	if !ok {
		return ext.EndGroups
	}
	if !staffFwdBlockReads.IsAdmin(b, chat.Id, query.From.Id) {
		text, _ := tr.GetString("staff_cb_admins_only")
		answerStaffCallback(b, query, text, true)
		return ext.EndGroups
	}

	ctx := context.Background()
	rows, err := staffFwdBlockReads.List(ctx, chat.Id)
	if err != nil {
		log.Errorf("[Staff] blocked sources press: list of chat %d: %v", chat.Id, err)
		text, _ := tr.GetString("staff_check_failed")
		answerStaffCallback(b, query, text, true)
		return ext.EndGroups
	}
	action, err := staffFwdBlockReads.Rules(ctx, chat.Id)
	if err != nil {
		log.Errorf("[Staff] blocked sources press: action of chat %d: %v", chat.Id, err)
		text, _ := tr.GetString("staff_check_failed")
		answerStaffCallback(b, query, text, true)
		return ext.EndGroups
	}

	answerStaffCallback(b, query, "", false)
	text, keyboard := renderStaffFwdBlocks(tr, rows, action, offset)
	_ = editStaffMessage(b, query.Message, text, keyboard)
	return ext.EndGroups
}
