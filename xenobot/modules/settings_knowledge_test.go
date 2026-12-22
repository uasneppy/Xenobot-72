//go:build testtools

package modules

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/config"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/knowledgebase"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

func newSettingsKnowledgeEnv(t *testing.T, recall bool) *settingsListEnv {
	t.Helper()
	setCachedBotUsername(t, "XenobotTestBot")
	withChatProviders(t, true, true, true)
	env := newSettingsListEnv(t)
	if err := chatconv.SetRecallEnabled(context.Background(), env.chat.Id, recall, 1); err != nil {
		t.Fatalf("SetRecallEnabled: %v", err)
	}
	// The embed worker needs Conversations and the Message log too, so the Add gate asks for them.
	if err := chatconv.SetEnabled(context.Background(), env.chat.Id, true, 1); err != nil {
		t.Fatalf("SetEnabled: %v", err)
	}
	if err := chatconv.SetLogEnabled(context.Background(), env.chat.Id, true, 1); err != nil {
		t.Fatalf("SetLogEnabled: %v", err)
	}
	t.Cleanup(func() { _ = knowledgebase.DeleteChat(context.Background(), env.chat.Id) })
	chatSwap(t, &settingsKnowledgeConvFresh, settingsKnowledgeConvFresh)
	chatSwap(t, &settingsKnowledgeDownload, settingsKnowledgeDownload)
	return env
}

func settingsKnowledgeAdmin(t *testing.T, env *settingsListEnv) gotgbot.User {
	t.Helper()
	listEditAdmin(env.settingsEnv, env.chat, env.admin, true)
	return env.admin
}

func settingsKnowledgeOpen(t *testing.T, env *settingsListEnv, user gotgbot.User) *settingsBlacklistMenu {
	t.Helper()
	m := settingsListOpenMenuPage(env, env.chat, user, settingsPageKnowledge)
	text, _ := m.last()
	if !strings.Contains(text, staffMarker("settings_page_knowledge")) {
		t.Fatalf("op&p=kb did not open the Knowledge page:\n%s", text)
	}
	return m
}

func TestSettingsKnowledgeOffMain(t *testing.T) {
	if len(settingsPages) != 35 {
		t.Fatalf("len(settingsPages) = %d, want 35", len(settingsPages))
	}
	if settingsMainOwnerRows != 17 {
		t.Fatalf("settingsMainOwnerRows = %d, want 17", settingsMainOwnerRows)
	}
	pg, ok := settingsPageByKey(settingsPageKnowledge)
	if !ok || !pg.OffMain || !pg.PrivateOnly {
		t.Fatalf("kb page registration = %+v, ok=%v (want OffMain and PrivateOnly)", pg, ok)
	}
	env := newSettingsKnowledgeEnv(t, true)
	admin := settingsKnowledgeAdmin(t, env)
	entries := settingsMainEntries(env.bot, i18n.MustNewTranslator("en"), &env.chat, true, true)
	for _, entry := range entries {
		if entry.Key == settingsPageKnowledge {
			t.Fatal("OffMain page kb appeared in settingsMainEntries")
		}
	}
	// Reached from the Lorebook page's Add row (P50-07), and opens directly via op.
	lb := settingsListOpenMenuPage(env, env.chat, admin, settingsPageLorebook)
	kbButton, ok := lb.markedButton("settings_btn_lb_knowledge")
	if !ok {
		t.Fatal("Lorebook page lacks the Knowledge button")
	}
	lb.tap(kbButton)
	if text, _ := lb.last(); !strings.Contains(text, staffMarker("settings_page_knowledge")) {
		t.Fatalf("Knowledge button did not open page kb:\n%s", text)
	}
}

func TestSettingsKnowledgeAddText(t *testing.T) {
	env := newSettingsKnowledgeEnv(t, true)
	admin := settingsKnowledgeAdmin(t, env)
	t.Cleanup(func() { settingsLorebookClearWait(t, env, admin.Id) })
	var offers []chatEmbedTask
	chatSwap(t, &chatEmbedOffer, func(task chatEmbedTask) bool {
		offers = append(offers, task)
		return true
	})

	m := settingsKnowledgeOpen(t, env, admin)
	text, _ := m.last()
	for _, want := range []string{staffMarker("settings_kb_intro"), staffMarker("settings_kb_empty")} {
		if !strings.Contains(text, want) {
			t.Errorf("empty Knowledge page lacks %q:\n%s", want, text)
		}
	}
	addBtn, ok := m.markedButton("settings_btn_kb_add")
	if !ok {
		t.Fatal("Add button missing")
	}
	m.tap(addBtn)
	if !env.redis.Exists(settingsInputKey(admin.Id)) {
		t.Fatal("pressing Add left no wait")
	}

	long := "Bunker guide\n" + strings.Repeat("the bunker opens at six. ", 80) // >1500 runes: two chunks
	before := len(env.fake.sentTo(admin.Id))
	settingsListDoorSay(env, admin, long)
	saved := settingsListDoorReply(t, env, admin, before, "settings_kb_saved", "settings_kb_count")
	if !strings.Contains(sentText(saved), "<code>Bunker guide</code>") {
		t.Fatalf("saved page lacks the title line:\n%s", sentText(saved))
	}
	settingsEditWaitGone(t, env.settingsEnv, admin)

	docs, err := knowledgebase.List(context.Background(), env.chat.Id)
	if err != nil || len(docs) != 1 || docs[0].Title != "Bunker guide" || docs[0].Bytes != len(long) {
		t.Fatalf("docs = %+v, %v", docs, err)
	}
	if len(offers) != 2 || offers[0].kbChunkID == 0 || utf8.RuneCountInString(offers[0].kbText) != 1500 {
		t.Fatalf("embed offers = %+v, want two chunk offers with a 1500-rune first chunk", offers)
	}
}

func TestSettingsKnowledgeAddFileAndRefusals(t *testing.T) {
	env := newSettingsKnowledgeEnv(t, true)
	admin := settingsKnowledgeAdmin(t, env)
	t.Cleanup(func() { settingsLorebookClearWait(t, env, admin.Id) })
	downloads := 0
	chatSwap(t, &settingsKnowledgeDownload, func(ctx context.Context, b *gotgbot.Bot, fileID string, maxBytes int64) ([]byte, string, error) {
		downloads++
		switch fileID {
		case "badutf8":
			return []byte{0xff, 0xfe, 'x'}, "", nil
		case "dlfail":
			return nil, "getFile failed", errors.New("telegram getFile: down")
		case "blank":
			return []byte(" \n\t \r\n  "), "", nil
		case "empty":
			return nil, "", nil
		default:
			return []byte("the bunker opens at six on saturday"), "", nil
		}
	})

	m := settingsKnowledgeOpen(t, env, admin)
	addBtn, ok := m.markedButton("settings_btn_kb_add")
	if !ok {
		t.Fatal("Add button missing")
	}
	m.tap(addBtn)
	sayDoc := func(fileID, name string, size int64) {
		t.Helper()
		sendPrivateMessage(env.settingsEnv, admin, gotgbot.Message{
			Document: &gotgbot.Document{FileId: fileID, FileName: name, FileSize: size},
		})
	}
	waitKept := func() {
		t.Helper()
		if !env.redis.Exists(settingsInputKey(admin.Id)) {
			t.Fatal("a refusal ended the wait, want it kept")
		}
	}

	before := len(env.fake.sentTo(admin.Id))
	sayDoc("f1", "notes.pdf", 100)
	settingsListDoorReply(t, env, admin, before, "settings_kb_refuse_type")
	waitKept()
	if downloads != 0 {
		t.Fatalf("downloads = %d, want 0 (type refused before download)", downloads)
	}

	before = len(env.fake.sentTo(admin.Id))
	sayDoc("f1", "notes.txt", knowledgebase.MaxDocBytes+1)
	settingsListDoorReply(t, env, admin, before, "settings_kb_refuse_large")
	waitKept()
	if downloads != 0 {
		t.Fatalf("downloads = %d, want 0 (size refused before download)", downloads)
	}

	before = len(env.fake.sentTo(admin.Id))
	sayDoc("badutf8", "notes.txt", 3)
	settingsListDoorReply(t, env, admin, before, "settings_kb_refuse_utf8")
	waitKept()

	before = len(env.fake.sentTo(admin.Id))
	sayDoc("dlfail", "notes.txt", 10)
	settingsListDoorReply(t, env, admin, before, "settings_kb_refuse_download")
	waitKept()

	// Review B21: a file of nothing but whitespace (or of no bytes) is refused as blank, not stored as a chunk
	// that can never be embedded.
	for _, fileID := range []string{"blank", "empty"} {
		before = len(env.fake.sentTo(admin.Id))
		sayDoc(fileID, "notes.txt", 10)
		settingsListDoorReply(t, env, admin, before, "settings_entries_refuse_blank")
		waitKept()
	}

	if docs, _ := knowledgebase.List(context.Background(), env.chat.Id); len(docs) != 0 {
		t.Fatalf("refusals stored %+v", docs)
	}

	// The same wait still accepts a good file; its name without extension is the title.
	before = len(env.fake.sentTo(admin.Id))
	sayDoc("good", "Saturday Plan.txt", 34)
	saved := settingsListDoorReply(t, env, admin, before, "settings_kb_saved")
	if !strings.Contains(sentText(saved), "<code>Saturday Plan</code>") {
		t.Fatalf("saved page lacks the file title:\n%s", sentText(saved))
	}
	settingsEditWaitGone(t, env.settingsEnv, admin)
	docs, err := knowledgebase.List(context.Background(), env.chat.Id)
	if err != nil || len(docs) != 1 || docs[0].Title != "Saturday Plan" {
		t.Fatalf("docs = %+v, %v", docs, err)
	}
}

func TestSettingsKnowledgeGates(t *testing.T) {
	t.Run("recall off refuses Add before any wait", func(t *testing.T) {
		env := newSettingsKnowledgeEnv(t, false)
		admin := settingsKnowledgeAdmin(t, env)
		m := settingsKnowledgeOpen(t, env, admin)
		addBtn, ok := m.markedButton("settings_btn_kb_add")
		if !ok {
			t.Fatal("Add button missing")
		}
		m.tap(addBtn)
		if text, _ := m.last(); !strings.Contains(text, staffMarker("settings_kb_need_recall")) {
			t.Fatalf("Add with recall off drew:\n%s\nwant settings_kb_need_recall", text)
		}
		if env.redis.Exists(settingsInputKey(admin.Id)) {
			t.Fatal("a refused Add created a wait")
		}
	})

	t.Run("no key refuses Add before any wait", func(t *testing.T) {
		env := newSettingsKnowledgeEnv(t, true)
		cfg := config.AppConfig
		prevKey := cfg.GeminiAPIKey
		cfg.GeminiAPIKey = ""
		t.Cleanup(func() { cfg.GeminiAPIKey = prevKey })
		admin := settingsKnowledgeAdmin(t, env)
		m := settingsKnowledgeOpen(t, env, admin)
		addBtn, ok := m.markedButton("settings_btn_kb_add")
		if !ok {
			t.Fatal("Add button missing")
		}
		m.tap(addBtn)
		if text, _ := m.last(); !strings.Contains(text, staffMarker("settings_kb_no_key")) {
			t.Fatalf("Add without a key drew:\n%s\nwant settings_kb_no_key", text)
		}
		if env.redis.Exists(settingsInputKey(admin.Id)) {
			t.Fatal("a refused Add created a wait")
		}
	})

	t.Run("the key vanishing between press and message stores nothing", func(t *testing.T) {
		env := newSettingsKnowledgeEnv(t, true)
		admin := settingsKnowledgeAdmin(t, env)
		t.Cleanup(func() { settingsLorebookClearWait(t, env, admin.Id) })
		m := settingsKnowledgeOpen(t, env, admin)
		addBtn, ok := m.markedButton("settings_btn_kb_add")
		if !ok {
			t.Fatal("Add button missing")
		}
		m.tap(addBtn)
		if !env.redis.Exists(settingsInputKey(admin.Id)) {
			t.Fatal("pressing Add left no wait")
		}
		cfg := config.AppConfig
		prevKey := cfg.GeminiAPIKey
		cfg.GeminiAPIKey = ""
		t.Cleanup(func() { cfg.GeminiAPIKey = prevKey })
		before := len(env.fake.sentTo(admin.Id))
		settingsListDoorSay(env, admin, "A document typed after the key vanished.")
		settingsListDoorReply(t, env, admin, before, "settings_kb_no_key")
		settingsEditWaitGone(t, env.settingsEnv, admin)
		if docs, _ := knowledgebase.List(context.Background(), env.chat.Id); len(docs) != 0 {
			t.Fatalf("stored despite the vanished key: %+v", docs)
		}
	})

	t.Run("without can_change_info Add is refused, and a demoted typist stores nothing", func(t *testing.T) {
		env := newSettingsKnowledgeEnv(t, true)
		admin := env.admin
		t.Cleanup(func() { settingsLorebookClearWait(t, env, admin.Id) })
		m := settingsKnowledgeOpen(t, env, admin)
		addBtn, ok := m.markedButton("settings_btn_kb_add")
		if !ok {
			t.Fatal("Add button missing")
		}
		m.tap(addBtn)
		if ans, alert := env.lastAnswer(); !alert || ans != staffMarker("settings_no_change_info") {
			t.Fatalf("Add without the right answered %q (alert %v)", ans, alert)
		}
		if env.redis.Exists(settingsInputKey(admin.Id)) {
			t.Fatal("a refused Add created a wait")
		}

		listEditAdmin(env.settingsEnv, env.chat, admin, true)
		m.tap(addBtn)
		if !env.redis.Exists(settingsInputKey(admin.Id)) {
			t.Fatal("pressing Add with the right left no wait")
		}
		listEditAdmin(env.settingsEnv, env.chat, admin, false)
		before := len(env.fake.sentTo(admin.Id))
		settingsListDoorSay(env, admin, "A document typed after demotion.")
		settingsListDoorReply(t, env, admin, before, "settings_no_change_info")
		settingsEditWaitGone(t, env.settingsEnv, admin)
		if docs, _ := knowledgebase.List(context.Background(), env.chat.Id); len(docs) != 0 {
			t.Fatalf("demoted typist stored %+v", docs)
		}
	})

	t.Run("the fifth document fills the gate", func(t *testing.T) {
		env := newSettingsKnowledgeEnv(t, true)
		admin := settingsKnowledgeAdmin(t, env)
		ctx := context.Background()
		for i := 0; i < knowledgebase.MaxDocs; i++ {
			if _, _, result, err := knowledgebase.Add(ctx, env.chat.Id, "Doc", []byte("text"), admin.Id); err != nil || result != knowledgebase.Added {
				t.Fatalf("seed Add = %v, %v", result, err)
			}
		}
		m := settingsKnowledgeOpen(t, env, admin)
		addBtn, ok := m.markedButton("settings_btn_kb_add")
		if !ok {
			t.Fatal("Add button missing")
		}
		m.tap(addBtn)
		if text, _ := m.last(); !strings.Contains(text, staffMarker("settings_kb_full")) {
			t.Fatalf("Add at the cap drew:\n%s\nwant settings_kb_full", text)
		}
		if env.redis.Exists(settingsInputKey(admin.Id)) {
			t.Fatal("Add at the cap created a wait")
		}
	})
}

// TestSettingsKnowledgeTypedFullNamesTheCap (review B22): a typed document that meets a list another admin
// filled after the Add press is refused with the cap filled in, not a literal {max}, and the wait ends.
func TestSettingsKnowledgeTypedFullNamesTheCap(t *testing.T) {
	env := newSettingsKnowledgeEnv(t, true)
	admin := settingsKnowledgeAdmin(t, env)
	t.Cleanup(func() { settingsLorebookClearWait(t, env, admin.Id) })
	chatSwap(t, &chatEmbedOffer, func(chatEmbedTask) bool { return true })

	m := settingsKnowledgeOpen(t, env, admin)
	addBtn, ok := m.markedButton("settings_btn_kb_add")
	if !ok {
		t.Fatal("Add button missing")
	}
	m.tap(addBtn)
	if !env.redis.Exists(settingsInputKey(admin.Id)) {
		t.Fatal("pressing Add left no wait")
	}
	ctx := context.Background()
	for i := 0; i < knowledgebase.MaxDocs; i++ {
		if _, _, result, err := knowledgebase.Add(ctx, env.chat.Id, "Doc", []byte("text"), admin.Id); err != nil || result != knowledgebase.Added {
			t.Fatalf("seed Add = %v, %v", result, err)
		}
	}

	before := len(env.fake.sentTo(admin.Id))
	settingsListDoorSay(env, admin, "One document too many\nIt arrives after the list filled up.")
	reply := sentText(settingsListDoorReply(t, env, admin, before, "settings_kb_full", "settings_edit_wait_stopped"))
	if want := staffMarker("settings_kb_full") + " " + strconv.Itoa(knowledgebase.MaxDocs); !strings.Contains(reply, want) {
		t.Errorf("the full reply %q lacks the cap %q", reply, want)
	}
	if strings.Contains(reply, "{max}") {
		t.Errorf("the full reply shows a raw placeholder: %q", reply)
	}
	settingsEditWaitGone(t, env.settingsEnv, admin)
	if docs, _ := knowledgebase.List(ctx, env.chat.Id); len(docs) != knowledgebase.MaxDocs {
		t.Fatalf("docs after the refused sixth = %d, want %d", len(docs), knowledgebase.MaxDocs)
	}
}

func TestSettingsKnowledgeDelete(t *testing.T) {
	env := newSettingsKnowledgeEnv(t, true)
	admin := settingsKnowledgeAdmin(t, env)
	ctx := context.Background()
	docID, chunkIDs, _, err := knowledgebase.Add(ctx, env.chat.Id, "Guide", []byte("the bunker opens at six"), admin.Id)
	if err != nil || len(chunkIDs) != 1 {
		t.Fatalf("seed Add = %d %v %v", docID, chunkIDs, err)
	}
	if err := knowledgebase.SetChunkEmbedding(ctx, env.chat.Id, chunkIDs[0], recallVec(1, 0)); err != nil {
		t.Fatal(err)
	}

	m := settingsKnowledgeOpen(t, env, admin)
	idStr := strconv.FormatInt(docID, 10)
	m.press("a", settingsKnowledgeActAsk, "r", idStr, "v", "1")
	card, _ := m.last()
	if !strings.Contains(card, staffMarker("settings_kb_delete_ask")+" Guide") {
		t.Fatalf("delete card wrong:\n%s", card)
	}
	m.press("a", settingsKnowledgeActYes, "r", idStr, "e", settingsCardExpiry(time.Now()))
	after, _ := m.last()
	if !strings.Contains(after, staffMarker("settings_kb_removed")+" Guide") {
		t.Fatalf("removed notice missing:\n%s", after)
	}
	if docs, _ := knowledgebase.List(ctx, env.chat.Id); len(docs) != 0 {
		t.Fatalf("docs after delete = %+v", docs)
	}
	if got, _ := knowledgebase.Candidates(ctx, env.chat.Id); len(got) != 0 {
		t.Fatalf("chunks after delete = %+v", got)
	}

	// A foreign ID deletes nothing.
	docID2, _, _, err := knowledgebase.Add(ctx, env.chat.Id, "Other", []byte("keep me"), admin.Id)
	if err != nil {
		t.Fatal(err)
	}
	m.press("a", settingsKnowledgeActYes, "r", strconv.FormatInt(docID2+9999, 10), "e", settingsCardExpiry(time.Now()))
	if docs, _ := knowledgebase.List(ctx, env.chat.Id); len(docs) != 1 || docs[0].ID != docID2 {
		t.Fatalf("foreign delete changed docs = %+v", docs)
	}
}

func TestSettingsKnowledgeForged(t *testing.T) {
	env := newSettingsKnowledgeEnv(t, true)
	owner := settingsFiltersOwner(env, env.chat)
	groupMsg := env.openMenu(owner)
	chatIDStr := strconv.FormatInt(env.chat.Id, 10)
	gcmBefore := len(callsToChat(env.fake.staffBotClient, "getChatMember", env.chat.Id))

	cases := [][]string{
		{"a", settingsKnowledgeActPager, "u", chatIDStr, "v", "1"},
		{"a", settingsKnowledgeActPager, "c", chatIDStr, "v", "1", "extra", "1"},
		{"a", settingsKnowledgeActAsk, "c", chatIDStr, "r", "0", "v", "1"},
		{"a", settingsKnowledgeActAsk, "c", chatIDStr, "r", "abc", "v", "1"},
		{"a", settingsKnowledgeActAsk, "u", chatIDStr, "r", "1", "v", "1"},
		{"a", settingsKnowledgeActYes, "u", chatIDStr, "r", "1", "e", "123"},
		{"a", settingsKnowledgeActYes, "c", chatIDStr, "r", "0", "e", "123"},
		{"a", settingsKnowledgeActAdd, "u", chatIDStr},
		{"a", settingsKnowledgeActAdd, "c", chatIDStr, "extra", "1"},
		{"a", settingsKnowledgeActCancel, "u", chatIDStr, "t", "d"},
		{"a", settingsKnowledgeActCancel, "c", chatIDStr, "t", "bad"},
	}
	for i, kv := range cases {
		m := map[string]string{}
		for j := 0; j+1 < len(kv); j += 2 {
			m[kv[j]] = kv[j+1]
		}
		env.press(owner, groupMsg, m)
		if gcmAfter := len(callsToChat(env.fake.staffBotClient, "getChatMember", env.chat.Id)); gcmAfter != gcmBefore {
			t.Fatalf("forged press case %d (%v) triggered getChatMember", i, m)
		}
	}
}

func TestSettingsKnowledgeStaffGroupHidden(t *testing.T) {
	env := newSettingsKnowledgeEnv(t, true)
	admin := settingsKnowledgeAdmin(t, env)
	chatSwap(t, &settingsKnowledgeStaffLookup, func(chatID int64) (*models.StaffGroup, error) {
		return &models.StaffGroup{ChatID: chatID}, nil
	})
	if !settingsKnowledgeHidden(&env.chat) {
		t.Fatal("the Knowledge page is not hidden in a Staff Group")
	}
	// Opening it by op is refused: the press answers an alert and edits nothing.
	m := settingsListOpenMenuPage(env, env.chat, admin, settingsPageKnowledge)
	if _, alert := env.lastAnswer(); !alert {
		t.Fatal("opening the Knowledge page in a Staff Group was not refused")
	}
	_ = m
}

func TestSettingsKnowledgeCallbackBytes(t *testing.T) {
	withRealLocales(t)
	def := settingsKnowledgeDef()
	v := settingsView{
		Tr: i18n.MustNewTranslator("en"), Private: true, OwnerKey: "c", OwnerValue: "-1001234567890",
		GroupID: -1001234567890, GroupTitle: "Group", OpenerName: "Admin",
	}
	entries := []settingsListEntry{{ID: 99999999999999999, Text: "Guide", Detail: "204800 B"}}
	screen := renderSettingsList(v, def, entries, 1, "")
	for _, row := range screen.Keyboard.InlineKeyboard {
		for _, btn := range row {
			if len(btn.CallbackData) > 64 {
				t.Errorf("callback %q is %d bytes, want at most 64", btn.CallbackData, len(btn.CallbackData))
			}
		}
	}
}

func TestSettingsKnowledgePageFitsEveryLocale(t *testing.T) {
	withRealLocales(t)
	def := settingsKnowledgeDef()
	title40 := strings.Repeat("&", 40)
	entries := make([]settingsListEntry, knowledgebase.MaxDocs)
	for i := range entries {
		entries[i] = settingsListEntry{
			ID:     99999999999999900 + int64(i),
			Text:   title40,
			Detail: "204800 B",
		}
	}
	for _, code := range memberReqScreenLanguages {
		t.Run(code, func(t *testing.T) {
			tr := i18n.MustNewTranslator(code)
			v := settingsView{
				Tr: tr, Private: true, OwnerKey: "c", OwnerValue: "-1001234567890",
				GroupID: -1001234567890, GroupTitle: strings.Repeat("Ж", 64), OpenerName: "Admin",
			}
			screen := renderSettingsList(v, def, entries, 1, "")
			if units := panelUTF16Len(screen.Text); units == 0 || units > 3800 {
				t.Errorf("%s: list UTF-16 length = %d, want 1..3800", code, units)
			}
			if screen.Omitted != 0 {
				t.Errorf("%s: Omitted = %d, want 0", code, screen.Omitted)
			}
		})
	}
}
