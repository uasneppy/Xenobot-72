//go:build testtools

package modules

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/reportcards"
)

// TestReportCardBanRemovesTheMessage: Kick and Ban act first, then delete the message and its album.
func TestReportCardBanRemovesTheMessage(t *testing.T) {
	album := func(t *testing.T) *reportEnv {
		e := newReportEnv(t)
		withForgetting(t, e.chat.Id)
		for _, id := range []int64{505, 506} {
			modAlbumAdd(e.chat.Id, "album", id, e.member.Id)
		}
		lastMessagesSeed(t, e.chat.Id, e.member.Id, deletionNow(), 504, 505, 506)
		e.report(t, e.users[0], 505)
		return e
	}
	for action, method := range map[string]string{reportActKick: "unbanChatMember", reportActBan: "banChatMember"} {
		t.Run(action, func(t *testing.T) {
			e := album(t)
			e.act(t, e.admin, action)
			methods := eventMsgMethods(e.raw)
			if punish, remove := eventMsgIndex(methods, method), eventMsgIndex(methods, "deleteMessages"); punish < 0 || remove < punish {
				t.Fatalf("calls = %v, want %s before deleteMessages", methods, method)
			}
			if got := bulkDeletes(t, e.raw.callsFor("deleteMessages")); len(got) != 1 || !slices.Equal(got[0], []int64{505, 506}) {
				t.Errorf("deleted %v, want the album", got)
			}
			wantForgotten(t, e.chat.Id, []int64{505, 506}, 504)
			if rows := e.records(t); len(rows) != 1 || rows[0].Action != map[string]string{reportActKick: "kick", reportActBan: "ban"}[action] || rows[0].MessageID != 505 {
				t.Errorf("records = %+v, want one, naming the message", rows)
			}
			_, buttons := e.lastCard(t)
			last := buttons[len(buttons)-1]
			if has := strings.HasPrefix(last, "Delete their last messages (1)|wipe|v1|"); has != (action == reportActBan) {
				t.Errorf("closed card = %q, want the clean-up button after a ban only", buttons)
			}
		})
	}

	t.Run("a refused ban deletes nothing", func(t *testing.T) {
		e := album(t)
		e.client.fail["banChatMember"] = &gotgbot.TelegramError{Code: 400, Description: "Bad Request: not enough rights"}
		e.act(t, e.admin, reportActBan)
		if n := len(e.raw.callsFor("deleteMessages")) + len(e.raw.callsFor("deleteMessage")); n != 0 || len(e.records(t)) != 0 {
			t.Errorf("deletions = %d records = %d, want none", n, len(e.records(t)))
		}
	})

	t.Run("an admin who may not delete only bans", func(t *testing.T) {
		e := album(t)
		e.client.members[fmt.Sprint(e.admin.Id)] = reportAdminJSON(e.admin.Id, true, false, false)
		e.act(t, e.admin, reportActBan)
		if n := len(e.raw.callsFor("deleteMessages")) + len(e.raw.callsFor("deleteMessage")); n != 0 {
			t.Errorf("deletions = %d, want none", n)
		}
		if rows := e.records(t); len(rows) != 1 || rows[0].MessageID != 0 {
			t.Errorf("records = %+v, want the ban alone", rows)
		}
	})

	t.Run("a failed deletion leaves the ban", func(t *testing.T) {
		e := album(t)
		for _, method := range []string{"deleteMessages", "deleteMessage"} {
			e.client.fail[method] = &gotgbot.TelegramError{Code: 400, Description: "Bad Request: message can't be deleted"}
		}
		e.act(t, e.admin, reportActBan)
		if rows := e.records(t); len(rows) != 1 || rows[0].Action != modrecords.ActionBan || rows[0].MessageID != 0 {
			t.Errorf("records = %+v, want the ban", rows)
		}
		if e.row(t).State != reportcards.StateClosed {
			t.Error("the card stayed open")
		}
	})

	t.Run("a card of the older kind", func(t *testing.T) {
		e := album(t)
		seedCallbackAdmins(t, e.chat.Id,
			gotgbot.MergedChatMember{Status: "administrator", User: e.admin, CanRestrictMembers: true, CanDeleteMessages: true},
			gotgbot.MergedChatMember{Status: "administrator", User: e.bot.User, CanRestrictMembers: true, CanDeleteMessages: true})
		e.press(t, e.admin, e.chat, 950, encodeCallbackData("report", map[string]string{
			"a": "ban", "u": fmt.Sprint(e.member.Id), "m": "505",
		}))
		if got := bulkDeletes(t, e.raw.callsFor("deleteMessages")); len(got) != 1 || !slices.Equal(got[0], []int64{505, 506}) {
			t.Errorf("deleted %v, want the album", got)
		}
		if _, buttons := e.lastCard(t); len(buttons) != 1 || !strings.Contains(buttons[0], "|wipe|v1|") {
			t.Errorf("card = %q, want the clean-up button", buttons)
		}
		if rows := e.records(t); len(rows) != 1 || rows[0].Action != modrecords.ActionBan || rows[0].MessageID != 505 {
			t.Errorf("records = %+v, want one ban", rows)
		}
	})
}
