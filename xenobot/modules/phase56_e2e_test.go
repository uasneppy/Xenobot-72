//go:build testtools

package modules

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db/knowledgebase"
	"github.com/uasneppy/Xenobot-72/xenobot/db/recall"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

// TestPhase56EndToEnd is Phase 56 through the real dispatcher and workers with only Telegram, the clock and
// the providers faked: a reply finds an old chunk by a name while the embed call fails, /reboot drops the
// bot's own lines from the next request, a follow-up stays silent after reading the room, and a word the lore
// run proposed is added by an admin's presses and used in the next reply.
func TestPhase56EndToEnd(t *testing.T) {
	defer raidPosts.wait()
	ctx := context.Background()

	t.Run("word recall without an embedding", func(t *testing.T) {
		defer raidPosts.wait()
		env := newChatRecallEnv(t)
		t.Cleanup(func() {
			_ = recall.DeleteChat(ctx, env.chatID)
			_ = knowledgebase.DeleteChat(ctx, env.chatID)
		})
		failing := false
		calls := 0
		chatRecallStubEmbed(t, &calls, nil, func(int, string) ([]float32, error) {
			if failing {
				return nil, errors.New("embedding is down")
			}
			vec := make([]float32, recall.Dim)
			vec[0] = 1
			return vec, nil
		})
		embedded := make(chan struct{}, 8)
		process := chatEmbedProcess
		chatSwap(t, &chatEmbedProcess, func(task chatEmbedTask) {
			process(task)
			embedded <- struct{}{}
		})
		restoreChatPool(t)

		member := env.member("Bob")
		env.fake.setStatus(member.Id, "member")
		for _, text := range []string{
			"домовилися з Анною про квитки на концерт, вона забере їх біля каси в суботу після обіду, дякую, добре",
			"погода сьогодні така, що краще сидіти вдома, пити гарячий чай і нікуди не поспішати",
			"хтось бачив нову серію вчора ввечері, бо я заснув на середині й тепер нічого не розумію",
			"на роботі знову ламався принтер, майстер прийшов тільки під вечір і забрав його з собою",
			"кіт знову скинув вазон з підвіконня і зробив вигляд, що він тут узагалі ні до чого",
			"треба купити хліб, молоко і щось солодке на вечір, бо вдома зовсім порожньо в шафі",
		} {
			env.deliver(env.message(member, text))
		}
		select {
		case <-embedded:
		case <-time.After(5 * time.Second):
			t.Fatal("the embed worker did not finish")
		}
		if got := chatRecallStored(t, env); len(got) == 0 || !strings.Contains(got[0].Text, "Анною") {
			t.Fatalf("stored chunks = %+v", got)
		}

		failing = true
		before := calls
		env.provider.script(chatAnswerText("У суботу."), chatAnswerText("Будь ласка."))
		env.deliver(env.mention(member, "що там із Анна?"))
		reqs := env.provider.calls()
		if len(reqs) != 1 || calls != before+1 {
			t.Fatalf("provider calls = %d, embed calls = %d", len(reqs), calls-before)
		}
		if !strings.Contains(reqs[0].User, "[Older messages from this group that may be related") ||
			!strings.Contains(reqs[0].User, "з Анною про квитки") {
			t.Errorf("the reply did not find the chunk by the name:\n%s", reqs[0].User)
		}

		// Small talk pulls nothing in.
		env.mr.FastForward(chatCooldown + time.Second)
		env.deliver(env.mention(env.member("Cat"), "Дякую, добре"))
		reqs = env.provider.calls()
		if len(reqs) != 2 || strings.Contains(reqs[1].User, "[Older messages from this group") {
			t.Errorf("small talk pulled in an old message (%d requests):\n%s", len(reqs), reqs[len(reqs)-1].User)
		}
	})

	t.Run("reboot", func(t *testing.T) {
		defer raidPosts.wait()
		env := newChatEnv(t)
		admin := rebootAdmin(env)
		member := env.member("Ben")
		const loop = "The tempe line is running as it always does today."
		env.provider.script(chatAnswerText(loop), chatAnswerText("Fine."))
		env.deliver(env.mention(member, "how is the tempe?"))
		history := chatReadHistoryEntriesThread(ctx, env.rc, env.chatID, 0)
		if len(history) != 2 {
			t.Fatalf("transcript = %+v", history)
		}
		// Telegram numbers a chat's messages in order, the fake numbers members' and the bot's apart.
		reboot := rebootCommand(env, admin, 0)
		reboot.MessageId = history[1].MessageID + 1
		env.deliver(reboot)
		env.mr.FastForward(chatCooldown + time.Second)
		env.deliver(env.mention(member, "status?"))
		calls := env.provider.calls()
		if len(calls) != 2 {
			t.Fatalf("provider calls = %d, want 2", len(calls))
		}
		if strings.Contains(calls[1].User, loop) || !strings.Contains(calls[1].User, "how is the tempe?") {
			t.Errorf("the request after /reboot:\n%s", calls[1].User)
		}
	})

	t.Run("a silent follow-up", func(t *testing.T) {
		defer raidPosts.wait()
		e := newRemembersE2E(t, true, false, true)
		alice, _ := e.tellPlan(t)
		const cancelled = "the driving test was called off, forget about it"
		e.deliver(e.message(alice, cancelled))

		e.at(t, 2026, time.December, 5, 10, 5)
		e.provider.script(chatAnswerText("<reply>" + chatprompt.SilenceToken + "</reply>"))
		if claimed := runFollowupCycle(ctx, e.bot); claimed != 1 {
			t.Fatalf("claimed %d rows, want 1", claimed)
		}
		calls := e.provider.calls()
		if len(calls) != 3 || !strings.Contains(calls[2].User, cancelled) || !strings.Contains(calls[2].Dynamic, chatprompt.SilenceToken) {
			t.Fatalf("the follow-up request did not read the room (%d requests):\n%s", len(calls), calls[len(calls)-1].User)
		}
		if sends := e.sends(); len(sends) != 1 {
			t.Errorf("sends = %q, want only the first reply", sends)
		}
		if rows := chatFollowupRows(t, e.chatID); len(rows) != 0 {
			t.Errorf("the silent row stayed: %+v", rows)
		}
	})

	t.Run("a proposed word is added and used", func(t *testing.T) {
		defer raidPosts.wait()
		e := newRemembersE2E(t, false, true, false)
		e.controlTap(t, settingsActToggle, settingsPresenceControlSlang, "group slang toggle")
		if !settingsPresenceStored(t, e.chatID).SlangEnabled {
			t.Fatal("the page did not turn Group slang on")
		}
		lorebookSettingsCleanup(t, e.chatID)
		t.Cleanup(func() { slangTestCleanup(t, e.chatID) })
		chatSwap(t, &chatLoreThreshold, int64(3))
		chatSwap(t, &chatLoreMinEntries, 2)

		const meaning = "the old pot by the window"
		alice, bob := e.member("Alice"), e.member("Bob")
		e.provider.script(chatAnswerText(chatSlangAnswer(chatLoreItem, [2]string{"kvitka", meaning})))
		e.deliver(e.message(alice, "somebody water the kvitka please"))
		e.deliver(e.message(bob, "the kvitka is fine, I watered it"))
		e.deliver(e.message(alice, "good, the kvitka had a hard week"))
		if got := chatSlangWaitingTerms(t, e.chatID); len(got) != 1 || got[0] != "kvitka" {
			t.Fatalf("waiting = %v", got)
		}

		ask := func(text string) chatRequest {
			e.mr.FastForward(chatCooldown + time.Second)
			e.provider.script(chatAnswerText("Noted."))
			e.deliver(e.mention(bob, text))
			calls := e.provider.calls()
			return calls[len(calls)-1]
		}
		if req := ask("what is a kvitka?"); strings.Contains(req.User+req.Background+req.Dynamic, meaning) {
			t.Fatalf("a waiting word reached the prompt:\n%s", req.User)
		}

		list := &settingsListEnv{settingsEnv: e.settings}
		page := settingsListOpenMenuPage(list, e.settings.chat, e.owner, settingsPageLorebook)
		// The chat environment draws the real locale, so the buttons are found by what they send.
		for _, act := range []string{settingsLorebookActSlang, settingsSlangActAdd} {
			_, keyboard := page.last()
			button, ok := settingsChatFind(t, keyboard, func(f map[string]string) bool { return f["a"] == act })
			if !ok {
				t.Fatalf("the menu has no %s button: %+v", act, keyboard)
			}
			page.tap(button)
		}
		if got := slangEntries(t, e.chatID); len(got) != 1 || got[0].Title != "kvitka" || got[0].Content != meaning {
			t.Fatalf("lorebook entries = %+v", got)
		}
		if req := ask("so where is the kvitka?"); !strings.Contains(req.User, meaning) {
			t.Errorf("the next reply does not use the added word:\n%s", req.User)
		}
	})
}
