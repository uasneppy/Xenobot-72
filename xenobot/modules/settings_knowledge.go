package modules

import (
	"context"
	"fmt"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/knowledgebase"
	"github.com/uasneppy/Xenobot-72/xenobot/db/staff"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

// The Knowledge page of the settings menu (page kb, Phase 50) is an OffMain, private-only
// table of the list engine reached from the Lorebook page and hidden in Staff Groups (fail
// closed). An admin with can_change_info adds a document by sending a .txt or .md file of
// at most 200 KB, or a long text message, to the typed door while recall is on; the chunks
// are embedded by the embed lane. Documents are deleted whole from the list.

const (
	// settingsPageKnowledge is the p value of the Knowledge page.
	settingsPageKnowledge = "kb"
	// settingsKnowledgeLineMax caps each title and detail on the list screen in runes.
	settingsKnowledgeLineMax = 24

	// settingsKnowledgeAct* are the Knowledge list action codes (verified collision-free).
	settingsKnowledgeActPager  = "qg"
	settingsKnowledgeActAsk    = "qx"
	settingsKnowledgeActYes    = "qd"
	settingsKnowledgeActAdd    = "qn"
	settingsKnowledgeActCancel = "qe"
)

// Seams swapped in tests to inject failures or inspect calls without mocking SQL directly.
var (
	settingsKnowledgeList        = knowledgebase.List
	settingsKnowledgeCount       = knowledgebase.Count
	settingsKnowledgeAdd         = knowledgebase.Add
	settingsKnowledgeDeleteDoc   = knowledgebase.DeleteDoc
	settingsKnowledgeStaffLookup = staff.GetStaffGroupFresh
	settingsKnowledgeConvFresh   = chatconv.GetFresh
	// settingsKnowledgeDownload fetches one uploaded document; a variable only so tests can
	// stub Telegram file downloads.
	settingsKnowledgeDownload = downloadTelegramFileBytes
)

func settingsKnowledgeHidden(group *gotgbot.Chat) bool {
	if group == nil {
		return true
	}
	row, err := settingsKnowledgeStaffLookup(group.Id)
	return err != nil || row != nil
}

func settingsKnowledgeRead(ctx context.Context, chatID int64) ([]settingsListEntry, error) {
	docs, err := settingsKnowledgeList(ctx, chatID)
	if err != nil {
		return nil, err
	}
	entries := make([]settingsListEntry, 0, len(docs))
	for _, d := range docs {
		entries = append(entries, settingsListEntry{
			ID:     d.ID,
			Text:   d.Title,
			Detail: fmt.Sprintf("%d B", d.Bytes),
		})
	}
	return entries, nil
}

func settingsKnowledgeEntry(ctx context.Context, chatID, id int64) (*settingsListEntry, error) {
	docs, err := settingsKnowledgeList(ctx, chatID)
	if err != nil {
		return nil, err
	}
	for _, d := range docs {
		if d.ID == id {
			entry := settingsListEntry{ID: d.ID, Text: d.Title, Detail: fmt.Sprintf("%d B", d.Bytes)}
			return &entry, nil
		}
	}
	return nil, nil
}

func settingsKnowledgeRemove(ctx context.Context, chatID, id int64) settingsListRemoval {
	entry, err := settingsKnowledgeEntry(ctx, chatID, id)
	if err != nil {
		return settingsListRemoval{Outcome: settingsListRemoveFailed}
	}
	if entry == nil {
		return settingsListRemoval{Outcome: settingsListRemoveGone}
	}
	deleted, err := settingsKnowledgeDeleteDoc(ctx, chatID, id)
	if err != nil {
		return settingsListRemoval{Outcome: settingsListRemoveFailed}
	}
	if !deleted {
		return settingsListRemoval{Outcome: settingsListRemoveGone}
	}
	return settingsListRemoval{Outcome: settingsListRemoved, Text: entry.Text}
}

func settingsKnowledgeCapText(tr *i18n.Translator) string {
	return settingsText(tr, "settings_kb_full", i18n.TranslationParams{"max": knowledgebase.MaxDocs})
}

// settingsKnowledgeGateScreen draws the Knowledge list with a warning notice, for an
// AddGate refusal.
func settingsKnowledgeGateScreen(p *settingsPress, key string) *settingsScreen {
	def, _ := settingsListByPage(settingsPageKnowledge)
	screen, err := settingsListDraw(p, def, 1, settingsNoticeWarn(settingsText(p.tr, key)))
	if err != nil {
		log.Warnf("[Settings] the %s list of chat %d could not be drawn for Add: %v", settingsPageKnowledge, p.group.Id, err)
		p.answer(settingsText(p.tr, "settings_cannot_open_alert"), true)
		return &settingsScreen{Text: settingsText(p.tr, "settings_cannot_open")}
	}
	return &screen
}

// settingsKnowledgeAddGate refuses the Add press before any wait is written when recall is
// off, when no embedding key is set, or when the chat already holds MaxDocs documents.
func settingsKnowledgeAddGate(p *settingsPress) *settingsScreen {
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	settings, err := settingsKnowledgeConvFresh(ctx, p.group.Id)
	if err != nil {
		log.Warnf("[Settings] the conversation setting of chat %d could not be read for Knowledge Add: %v", p.group.Id, err)
		p.answer(settingsText(p.tr, "settings_cannot_open_alert"), true)
		return &settingsScreen{Text: settingsText(p.tr, "settings_cannot_open")}
	}
	if !settingsKnowledgeRecallLive(settings) {
		return settingsKnowledgeGateScreen(p, "settings_kb_need_recall")
	}
	if !chatRecallKeySet() {
		return settingsKnowledgeGateScreen(p, "settings_kb_no_key")
	}
	return settingsListCapGate(p, settingsPageKnowledge, settingsKnowledgeCount, knowledgebase.MaxDocs, settingsKnowledgeCapText)
}

func settingsKnowledgePrompt(v settingsView, _ string) []string {
	return []string{
		settingsText(v.Tr, "settings_kb_wait"),
		settingsText(v.Tr, "settings_kb_wait_rules", i18n.TranslationParams{"max": knowledgebase.MaxDocBytes / 1024}),
	}
}

// settingsKnowledgeDocNameOK reports whether a file name ends .txt or .md (any case).
func settingsKnowledgeDocNameOK(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".txt") || strings.HasSuffix(lower, ".md")
}

// settingsKnowledgeFileTitle is the title of an uploaded file: its name without the
// extension, or "" when nothing usable remains.
func settingsKnowledgeFileTitle(name string) string {
	base := path.Base(name)
	if ext := path.Ext(base); ext != "" {
		base = strings.TrimSuffix(base, ext)
	}
	return settingsKnowledgeCleanTitle(base)
}

func settingsKnowledgeCleanTitle(s string) string {
	return strings.Join(strings.Fields(memberReqStripBidi(s)), " ")
}

// settingsKnowledgeTextTitle is the title of a typed text document: its first non-empty
// line, cleaned.
func settingsKnowledgeTextTitle(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if title := settingsKnowledgeCleanTitle(line); title != "" {
			return title
		}
	}
	return ""
}

// settingsKnowledgeTyped is the door's handler of a typed reply to the Knowledge wait
// (one step): the document is the sent file (.txt or .md, at most MaxDocBytes, UTF-8) or
// the message text. Validation refusals keep the wait; a store that lands offers every
// chunk to the embed lane. The door has already judged the page's right on the live
// member record before this runs (runList), so a demoted typist stores nothing.
func settingsKnowledgeTyped(r *settingsInputReply, _ settingsListPart) {
	chatID := r.wait.GroupID

	var data []byte
	var title string
	if doc := r.msg.Document; doc != nil {
		if !settingsKnowledgeDocNameOK(doc.FileName) {
			r.refuse(r.text("settings_kb_refuse_type"))
			return
		}
		if doc.FileSize > knowledgebase.MaxDocBytes {
			r.refuse(r.text("settings_kb_refuse_large", i18n.TranslationParams{"max": knowledgebase.MaxDocBytes / 1024}))
			return
		}
		downloaded, class, err := settingsKnowledgeDownload(context.Background(), r.b, doc.FileId, knowledgebase.MaxDocBytes)
		if err != nil {
			log.WithFields(log.Fields{"chat_id": chatID, "user_id": r.user.Id}).
				Debugf("[Settings] a knowledge document download failed: %s", class)
			r.refuse(r.text("settings_kb_refuse_download"))
			return
		}
		data = downloaded
		title = settingsKnowledgeFileTitle(doc.FileName)
		if title == "" {
			title = settingsKnowledgeTextTitle(string(data))
		}
	} else {
		text := r.msg.GetText()
		if strings.TrimSpace(text) == "" {
			r.refuse(r.text("settings_edit_refuse_need_text"))
			return
		}
		data = []byte(text)
		title = settingsKnowledgeTextTitle(text)
	}

	if len(data) > knowledgebase.MaxDocBytes {
		r.refuse(r.text("settings_kb_refuse_large", i18n.TranslationParams{"max": knowledgebase.MaxDocBytes / 1024}))
		return
	}
	if !utf8.Valid(data) {
		r.refuse(r.text("settings_kb_refuse_utf8"))
		return
	}
	if strings.TrimSpace(string(data)) == "" {
		// A blank file would store chunks that can never be embedded.
		r.refuse(r.text("settings_entries_refuse_blank"))
		return
	}
	if title == "" || utf8.RuneCountInString(title) > knowledgebase.MaxTitleRunes {
		r.refuse(r.text("settings_kb_refuse_title", i18n.TranslationParams{"max": knowledgebase.MaxTitleRunes}))
		return
	}
	_, chunks, err := knowledgebase.NormalizeDoc(title, data)
	if err != nil {
		r.refuse(r.text("settings_kb_refuse_title", i18n.TranslationParams{"max": knowledgebase.MaxTitleRunes}))
		return
	}

	// The gate conditions are re-judged at store time: recall or the key may have gone
	// away between the Add press and this message. Those ends are terminal.
	liveCtx, liveCancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	liveSettings, liveErr := settingsKnowledgeConvFresh(liveCtx, chatID)
	liveCancel()
	if liveErr != nil {
		log.Warnf("[Settings] the conversation setting of chat %d could not be read for a typed Knowledge reply: %v", chatID, liveErr)
		r.keep("settings_check_failed")
		return
	}
	if !settingsKnowledgeRecallLive(liveSettings) {
		r.end("settings_kb_need_recall")
		return
	}
	if !chatRecallKeySet() {
		r.end("settings_kb_no_key")
		return
	}

	claim, claimed := r.claimWait()
	if !claimed {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsReadTimeout)
	defer cancel()
	_, chunkIDs, result, err := settingsKnowledgeAdd(ctx, chatID, title, data, r.user.Id)
	if err != nil {
		log.Warnf("[Settings] a knowledge document of chat %d could not be saved for user %d: %v", chatID, r.user.Id, err)
		r.releaseWait(claim)
		r.refuse(r.text("common_settings_save_failed"))
		return
	}
	if result == knowledgebase.Full {
		r.finishWait(claim)
		// The text carries the cap, so it goes through the helper that fills {max}.
		r.endWith(settingsKnowledgeCapText(r.tr))
		return
	}
	r.finishWait(claim)
	for i, chunkID := range chunkIDs {
		chatEmbedOfferKB(chatID, chunkID, chunks[i]) // a refused offer is picked up by the sweep
	}
	log.WithFields(log.Fields{"chat_id": chatID, "user_id": r.user.Id, "chunks": len(chunkIDs)}).
		Info("[Settings] a knowledge document was added")
	r.sendSavedList(*r.list, title, r.text("settings_kb_saved"))
	r.closePrompt()
}

func settingsKnowledgeDef() settingsListDef {
	return settingsListDef{
		Key:          settingsPageKnowledge,
		Order:        93,
		Icon:         "📄",
		TitleKey:     "settings_page_knowledge",
		OffMain:      true,
		LineMax:      settingsKnowledgeLineMax,
		DetailSep:    " · ",
		BackFields:   map[string]string{"a": settingsActOpen, "p": settingsPageLorebook},
		PagerCode:    settingsKnowledgeActPager,
		AskCode:      settingsKnowledgeActAsk,
		YesCode:      settingsKnowledgeActYes,
		Right:        settingsRightChangeInfo,
		CountMax:     knowledgebase.MaxDocs,
		Hidden:       settingsKnowledgeHidden,
		Remove:       settingsKnowledgeRemove,
		DeleteAskKey: "settings_kb_delete_ask",
		RemovedKey:   "settings_kb_removed",
		Read:         settingsKnowledgeRead,
		Entry:        settingsKnowledgeEntry,
		Count:        settingsKnowledgeCount,
		EntryParam:   "title",
		IntroKey:     "settings_kb_intro",
		CountKey:     "settings_kb_count",
		EmptyKey:     "settings_kb_empty",
		AddCode:      settingsKnowledgeActAdd,
		CancelCode:   settingsKnowledgeActCancel,
		AddKey:       "settings_btn_kb_add",
		Prompt:       settingsKnowledgePrompt,
		Typed:        settingsKnowledgeTyped,
		AddGate:      settingsKnowledgeAddGate,
	}
}

func init() {
	registerSettingsList(settingsKnowledgeDef())
}

// settingsKnowledgeRecallLive is the part of the embed worker's gate the stored setting decides: Conversations,
// the Message log and the owner's recall switch must all be on, or the chunks of a new document would be shed.
func settingsKnowledgeRecallLive(s chatconv.Settings) bool {
	return s.Enabled && s.LogEnabled && s.RecallEnabled
}
