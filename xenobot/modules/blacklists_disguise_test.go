//go:build testtools

package modules

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	log "github.com/sirupsen/logrus"
	logrustest "github.com/sirupsen/logrus/hooks/test"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/blacklists"
	"github.com/uasneppy/Xenobot-72/xenobot/db/deletion"
	"github.com/uasneppy/Xenobot-72/xenobot/db/filteropts"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// TestBlacklistWatcherDisguisedWords: with Catch disguised words off a word written with look-alike
// letters passes as before; with it on the message is deleted and punished with the stored word's own
// action and the notice names the stored word; a plain match still wins; an option that cannot be read
// means off.
func TestBlacklistWatcherDisguisedWords(t *testing.T) {
	withModerationGoldenLocales(t)
	// The a is Cyrillic.
	const disguised = "best c\u0430sino in town"

	run := func(t *testing.T, on bool, text string) *botSite {
		t.Helper()
		s := newNoticeGoldenSite(t, deletion.KindBotAuto)
		t.Cleanup(func() {
			db.DB.Where("chat_id = ?", s.chat.Id).Delete(&models.ChatFilterOptions{})
			if err := blacklists.RemoveAllBlacklist(s.chat.Id); err != nil {
				t.Errorf("RemoveAllBlacklist error = %v", err)
			}
		})
		ctx := context.Background()
		for word, action := range map[string]string{"casino": "mute", "poker": "ban"} {
			if err := blacklists.AddBlacklistContext(ctx, s.chat.Id, word, action); err != nil {
				t.Fatalf("add %q: %v", word, err)
			}
		}
		if err := filteropts.SetCatchDisguised(ctx, s.chat.Id, on, 1); err != nil {
			t.Fatalf("set the switch: %v", err)
		}
		if err := blacklistsModule.blacklistWatcher(s.bot, noticeGoldenMessage(s, 101, text, false)); err != ext.ContinueGroups {
			t.Fatalf("blacklistWatcher error = %v, want ContinueGroups", err)
		}
		return s
	}
	untouched := func(t *testing.T, s *botSite) {
		t.Helper()
		for _, method := range []string{"deleteMessage", "restrictChatMember", "banChatMember", "sendMessage"} {
			if calls := s.client.callsFor(method); len(calls) != 0 {
				t.Errorf("%s called %d times, want none", method, len(calls))
			}
		}
	}
	punished := func(t *testing.T, s *botSite, method, word string) {
		t.Helper()
		blacklistTimedDeleted(t, s)
		warnTimedOnly(t, s, method)
		sends := s.client.callsFor("sendMessage")
		if len(sends) != 1 || !strings.Contains(fmt.Sprint(sends[0].Params["text"]), "'"+word+"'") {
			t.Errorf("notices = %v, want one naming %q", sends, word)
		}
	}

	t.Run("off", func(t *testing.T) { untouched(t, run(t, false, disguised)) })
	t.Run("on", func(t *testing.T) { punished(t, run(t, true, disguised), "restrictChatMember", "casino") })
	t.Run("a plain match wins", func(t *testing.T) {
		punished(t, run(t, true, disguised+" and poker"), "banChatMember", "poker")
	})
	t.Run("no disguise, no match and no switch read", func(t *testing.T) {
		reads := 0
		mreqSwap(t, &filterOptionsLookup, func(context.Context, int64) (filteropts.Options, error) {
			reads++
			return filteropts.Options{CatchDisguised: true}, nil
		})
		untouched(t, run(t, true, "best caz\u00edno in town \u2764\ufe0f"))
		if reads != 0 {
			t.Errorf("switch reads = %d, want 0 for a text with no disguised word", reads)
		}
	})
	t.Run("an unreadable option is off with one warning", func(t *testing.T) {
		mreqSwap(t, &filterOptionsLookup, func(context.Context, int64) (filteropts.Options, error) {
			return filteropts.Options{CatchDisguised: true}, errors.New("read failed")
		})
		hook := logrustest.NewGlobal()
		s := run(t, true, disguised)
		untouched(t, s)
		if err := blacklistsModule.blacklistWatcher(s.bot, noticeGoldenMessage(s, 102, disguised, false)); err != ext.ContinueGroups {
			t.Fatalf("blacklistWatcher error = %v, want ContinueGroups", err)
		}
		var warnings []string
		for _, entry := range hook.AllEntries() {
			if entry.Level <= log.WarnLevel && strings.Contains(entry.Message, "[Blacklists]") {
				warnings = append(warnings, entry.Message)
			}
		}
		if len(warnings) != 1 || strings.Contains(warnings[0], "sino") {
			t.Errorf("warnings = %q, want one without the text", warnings)
		}
	})
}
