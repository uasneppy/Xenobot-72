//go:build testtools

package modules

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/eventmsg"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/staff"
)

// fwdBlockRows builds n listed sources with distinct IDs and titles.
func fwdBlockRows(n int) []models.StaffForwardBlock {
	rows := make([]models.StaffForwardBlock, n)
	for i := range rows {
		rows[i] = models.StaffForwardBlock{SourceChatID: -1_000_000_000_000 - int64(i), SourceTitle: "Source " + strconv.Itoa(i)}
	}
	return rows
}

// fwdBlockKeys splits the view's keyboard into its paging buttons (action bs, by label) and its Back
// button, and fails on any other action or on data over 64 bytes.
func fwdBlockKeys(t *testing.T, keyboard gotgbot.InlineKeyboardMarkup) (paging map[string]string, back bool) {
	t.Helper()
	paging = map[string]string{}
	for _, row := range keyboard.InlineKeyboard {
		for _, button := range row {
			if len(button.CallbackData) > 64 {
				t.Errorf("callback data %q is %d bytes, want at most 64", button.CallbackData, len(button.CallbackData))
			}
			decoded, ok := decodeCallbackData(button.CallbackData, staffCallbackNamespace)
			if !ok {
				t.Fatalf("button %q has undecodable data %q", button.Text, button.CallbackData)
			}
			switch decoded.Fields["a"] {
			case staffActFwdBlocks:
				paging[button.Text] = decoded.Fields["o"]
			case staffActRefresh:
				back = decoded.Fields["p"] == "0"
			default:
				t.Errorf("button %q carries unexpected action %q", button.Text, decoded.Fields["a"])
			}
		}
	}
	return paging, back
}

func TestStaffFwdBlockRender(t *testing.T) {
	tr := panelMarkerTranslator(t)
	prev, next := staffMarker("staff_panel_prev"), staffMarker("staff_panel_next")
	rows := fwdBlockRows(45)

	pages := []struct {
		offset     int
		first      int
		shown      int
		prev, next string
	}{
		{offset: 0, first: 0, shown: 20, next: "20"},
		{offset: 20, first: 20, shown: 20, prev: "0", next: "40"},
		{offset: 40, first: 40, shown: 5, prev: "20"},
		// An offset past the end (the list shrank since the button was drawn) shows the last page.
		{offset: 400, first: 40, shown: 5, prev: "20"},
	}
	for _, p := range pages {
		t.Run(fmt.Sprintf("offset %d", p.offset), func(t *testing.T) {
			text, keyboard := renderStaffFwdBlocks(tr, rows, "mute", p.offset)
			if got := strings.Count(text, "• <code>"); got != p.shown {
				t.Fatalf("the page lists %d sources, want %d:\n%s", got, p.shown, text)
			}
			for i := p.first; i < p.first+p.shown; i++ {
				if !strings.Contains(text, "<code>"+strconv.FormatInt(rows[i].SourceChatID, 10)+"</code> Source "+strconv.Itoa(i)) {
					t.Errorf("source %d is missing from the page", i)
				}
			}
			if !strings.Contains(text, staffMarker("staff_fwdblock_list_header")) || !strings.Contains(text, staffMarker("staff_fwdblock_panel_hint")) {
				t.Errorf("the page has no header or hint:\n%s", text)
			}
			paging, back := fwdBlockKeys(t, keyboard)
			if paging[prev] != p.prev || paging[next] != p.next {
				t.Errorf("Prev = %q, Next = %q, want %q and %q", paging[prev], paging[next], p.prev, p.next)
			}
			if !back {
				t.Error("the page has no Back button to the panel")
			}
		})
	}

	t.Run("empty", func(t *testing.T) {
		text, keyboard := renderStaffFwdBlocks(tr, nil, "none", 0)
		if !strings.Contains(text, staffMarker("staff_fwdblock_list_empty")) || strings.Contains(text, "• ") {
			t.Fatalf("empty list shows %q, want the empty text and no entry", text)
		}
		if paging, back := fwdBlockKeys(t, keyboard); len(paging) != 0 || !back {
			t.Fatalf("empty list keyboard: paging %v, back %v, want Back only", paging, back)
		}
	})

	t.Run("titles are escaped", func(t *testing.T) {
		rows := []models.StaffForwardBlock{{SourceChatID: -1001, SourceTitle: `<b>Spam</b> & "co"`}}
		text, _ := renderStaffFwdBlocks(tr, rows, "ban", 0)
		if strings.Contains(text, "<b>Spam</b>") || !strings.Contains(text, "&lt;b&gt;Spam&lt;/b&gt;") {
			t.Fatalf("a title was not escaped: %s", text)
		}
	})
}

func TestStaffPanelRenderBlockedSourcesButton(t *testing.T) {
	tr := panelMarkerTranslator(t)
	_, keyboard := renderStaffPanel(tr, panelRenderGroup(), panelRows(2, func(i int) string { return "G" + strconv.Itoa(i) }), "xenobot", 0, time.Now())
	buttons, decoded := panelSplitKeyboard(t, keyboard)
	if len(buttons.blocked) != 1 {
		t.Fatalf("panel has %d Blocked Sources buttons, want 1", len(buttons.blocked))
	}
	if !strings.Contains(buttons.blocked[0].Text, staffMarker("staff_panel_fwdblock_button")) {
		t.Errorf("Blocked Sources label = %q, want staff_panel_fwdblock_button", buttons.blocked[0].Text)
	}
	if got := decoded[buttons.blocked[0].CallbackData]["o"]; got != "0" {
		t.Errorf("Blocked Sources offset = %q, want 0", got)
	}
	// It sits right under Recent actions.
	var order []string
	for _, row := range keyboard.InlineKeyboard {
		if d, ok := decodeCallbackData(row[0].CallbackData, staffCallbackNamespace); ok {
			order = append(order, d.Fields["a"])
		}
	}
	if len(order) < 3 || order[1] != staffActRecent || order[2] != staffActFwdBlocks {
		t.Errorf("panel rows = %v, want Refresh, Recent actions, Blocked Sources first", order)
	}
}

func TestStaffFwdBlockListPress(t *testing.T) {
	env := newStaffActionEnv(t, 1)
	ctx := context.Background()
	sources := []int64{uniqueModuleChatID(), uniqueModuleChatID()}
	for i, source := range sources {
		if _, err := staff.AddForwardBlock(ctx, env.staffChat, source, "Listed "+strconv.Itoa(i), env.owner); err != nil {
			t.Fatalf("list source %d: %v", source, err)
		}
	}
	if err := staff.SetForwardBlockAction(ctx, env.staffChat, env.owner, "none"); err != nil {
		t.Fatalf("set the action: %v", err)
	}

	admins := map[int64]bool{env.issuer.Id: true}
	saved := staffFwdBlockReads
	t.Cleanup(func() { staffFwdBlockReads = saved })
	staffFwdBlockReads.IsAdmin = func(_ *gotgbot.Bot, chatID, userID int64) bool {
		return chatID == env.staffChat && admins[userID]
	}
	press := encodeCallbackData(staffCallbackNamespace, map[string]string{"a": staffActFwdBlocks, "o": "0"})

	t.Run("an administrator sees the list", func(t *testing.T) {
		before := env.answerCount()
		env.tapData(env.issuer, env.staffChatObj(), 7001, press)
		if got := env.answerCount() - before; got != 1 {
			t.Errorf("the press was answered %d times, want once", got)
		}
		text := env.lastEditText(env.staffChat, 7001)
		for i, source := range sources {
			if !strings.Contains(text, strconv.FormatInt(source, 10)) || !strings.Contains(text, "Listed "+strconv.Itoa(i)) {
				t.Errorf("the list misses source %d:\n%s", source, text)
			}
		}
	})

	t.Run("a member who is not an administrator is refused", func(t *testing.T) {
		member := gotgbot.User{Id: env.issuer.Id + 200, FirstName: "Member"}
		env.fake.setMember(env.staffChat, member.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusMember})
		env.tapData(member, env.staffChatObj(), 7002, press)
		text, alert := env.lastAnswer()
		if !strings.Contains(text, staffMarker("staff_cb_admins_only")) || !alert {
			t.Errorf("answer = %q alert=%v, want the admins-only alert", text, alert)
		}
		if edits := env.edits(env.staffChat, 7002); len(edits) != 0 {
			t.Errorf("a non-administrator's press edited the message %d time(s), want none", len(edits))
		}
	})

	t.Run("a non-member is refused", func(t *testing.T) {
		outsider := gotgbot.User{Id: env.issuer.Id + 300, FirstName: "Outsider"}
		env.fake.setMember(env.staffChat, outsider.Id, staffFakeMember{Status: gotgbot.ChatMemberStatusLeft})
		admins[outsider.Id] = true // even a stale admin cache entry does not let a non-member in
		env.tapData(outsider, env.staffChatObj(), 7003, press)
		if text, _ := env.lastAnswer(); !strings.Contains(text, staffMarker("staff_cb_members_only")) {
			t.Errorf("answer = %q, want the members-only alert", text)
		}
		if edits := env.edits(env.staffChat, 7003); len(edits) != 0 {
			t.Errorf("a non-member's press edited the message %d time(s)", len(edits))
		}
	})

	t.Run("a read failure edits nothing", func(t *testing.T) {
		staffFwdBlockReads.List = func(context.Context, int64) ([]models.StaffForwardBlock, error) {
			return nil, errors.New("db down")
		}
		t.Cleanup(func() { staffFwdBlockReads.List = saved.List })
		env.tapData(env.issuer, env.staffChatObj(), 7004, press)
		if text, alert := env.lastAnswer(); !strings.Contains(text, staffMarker("staff_check_failed")) || !alert {
			t.Errorf("answer = %q alert=%v, want the check-failed alert", text, alert)
		}
		if edits := env.edits(env.staffChat, 7004); len(edits) != 0 {
			t.Errorf("a failed read edited the message %d time(s)", len(edits))
		}
	})

	t.Run("not a Staff Group", func(t *testing.T) {
		plain := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Plain"}
		env.tapData(env.issuer, plain, 7005, press)
		if text, _ := env.lastAnswer(); !strings.Contains(text, staffMarker("staff_cb_expired")) {
			t.Errorf("answer = %q, want the expired answer", text)
		}
	})
}

// TestForwardBlockDeleteNotice covers the deletion notice of the forward blocklist: with the action
// none, a deleted forward posts one notice per member and window (an album is one notice) that names
// the member and never the source; a stored custom text replaces the default; a punishment posts its
// own notice and no deletion notice; and a delete that did not happen posts nothing.
func TestForwardBlockDeleteNotice(t *testing.T) {
	noticeMarker := staffMarker("fwdblock_notice_deleted")

	t.Run("action none posts one notice per member and window", func(t *testing.T) {
		env := newFwdWatchEnv(t, "none")
		member := env.member()
		env.forward(member)
		env.forward(member) // the second item of an album
		sent := env.fake.sentTo(env.group)
		if len(sent) != 1 {
			t.Fatalf("notices sent = %d, want 1", len(sent))
		}
		text := fmt.Sprint(sent[0].Params["text"])
		if !strings.Contains(text, noticeMarker) || !strings.Contains(text, strconv.FormatInt(member.Id, 10)) {
			t.Fatalf("notice = %q, want the deletion notice naming the member", text)
		}
		fwdForbiddenInText(t, env, "the deletion notice", text)
		if got := len(env.deletedIDs()); got != 2 {
			t.Fatalf("deleted %d forwards, want both", got)
		}

		other := env.member()
		env.forward(other)
		if got := len(env.fake.sentTo(env.group)); got != 2 {
			t.Fatalf("a second member's forward sent %d notices in all, want 2", got)
		}
		env.clock.advance(forwardBlockPunishWindow + time.Second)
		env.forward(member)
		if got := len(env.fake.sentTo(env.group)); got != 3 {
			t.Fatalf("a forward after the window sent %d notices in all, want 3", got)
		}
	})

	t.Run("a custom text replaces the default", func(t *testing.T) {
		env := newFwdWatchEnv(t, "none")
		eventMsgStore(t, env.group, eventmsg.EventForwardDelete, "Removed a forward from {first}. Reason: {reason}")
		env.forward(env.member())
		sent := env.fake.sentTo(env.group)
		if len(sent) != 1 {
			t.Fatalf("notices sent = %d, want 1", len(sent))
		}
		text := fmt.Sprint(sent[0].Params["text"])
		if !strings.Contains(text, "Removed a forward from Member") || strings.Contains(text, noticeMarker) {
			t.Fatalf("notice = %q, want the custom text with the member's name", text)
		}
		fwdForbiddenInText(t, env, "the custom deletion notice", text)
	})

	t.Run("silenced, nothing is posted but the forward is deleted", func(t *testing.T) {
		env := newFwdWatchEnv(t, "none")
		eventMsgCleanup(t, env.group)
		if err := eventmsg.SetSilent(context.Background(), env.group, eventmsg.EventForwardDelete, eventmsg.DestGroup, true, env.owner); err != nil {
			t.Fatalf("silence the notice: %v", err)
		}
		env.forward(env.member())
		if deleted, _, sent := env.activity(env.group); deleted != 1 || sent != 0 {
			t.Fatalf("deleted %d, sent %d, want 1 and 0", deleted, sent)
		}
	})

	t.Run("a punishment posts its own notice only", func(t *testing.T) {
		env := newFwdWatchEnv(t, "mute")
		env.forward(env.member())
		sent := env.fake.sentTo(env.group)
		if len(sent) != 1 || strings.Contains(fmt.Sprint(sent[0].Params["text"]), noticeMarker) {
			t.Fatalf("sent %d message(s), want only the mute notice", len(sent))
		}
	})

	t.Run("a failed delete posts nothing", func(t *testing.T) {
		env := newFwdWatchEnv(t, "none")
		env.client.takeDeleteRight(env.group)
		env.forward(env.member())
		if _, _, sent := env.activity(env.group); sent != 0 {
			t.Fatalf("a forward that stayed sent %d notices", sent)
		}
	})

	t.Run("a delete Telegram refuses posts nothing", func(t *testing.T) {
		env := newFwdWatchEnv(t, "none")
		env.forward(env.member())
		refused := &gotgbot.TelegramError{Code: 400, Description: "Bad Request: message can't be deleted"}
		member := env.member()
		update := env.forwardUpdate(env.groupChat, &member, channelOrigin(env.source))
		env.bot.BotClient = deleteAnswer{env.bot.BotClient, update.Message.MessageId, refused}
		env.process(update)
		if got := len(env.fake.sentTo(env.group)); got != 1 {
			t.Fatalf("%d notices, want the one of the forward that went", got)
		}
	})
}
