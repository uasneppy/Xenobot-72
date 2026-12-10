//go:build testtools

package modules

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/lorebook"
	"github.com/uasneppy/Xenobot-72/xenobot/db/topicsummary"
)

func TestLongMemoryEndToEnd(t *testing.T) {
	withChatProviders(t, true, true, true)
	settings := settingsChatEnv(t)
	listEnv := &settingsListEnv{settingsEnv: settings}
	owner := settings.newOwner(settings.chat)
	admin := gotgbot.User{Id: owner.Id + 777, FirstName: "Moderator", Username: "mod_e2e"}
	settings.setAdminsAllowed(settings.chat.Id, true)
	listEditAdmin(settings, settings.chat, admin, true)
	settingsPresenceCleanup(t, settings.chat.Id)
	lorebookSettingsCleanup(t, settings.chat.Id)
	ctx := context.Background()
	t.Cleanup(func() {
		settingsLorebookClearWait(t, listEnv, admin.Id)
		_ = topicsummary.DeleteChat(ctx, settings.chat.Id)
		_ = lorebook.DeleteChat(ctx, settings.chat.Id)
	})

	// 1. Owner turns on Conversations + Message log from the Conversations settings page (p).
	ownerMenu := settingsChatOpenPrivate(t, settings, owner)
	tapOwner := func(a, control string) {
		t.Helper()
		_, kb := settings.lastEdit(owner.Id, ownerMenu)
		btn, ok := settingsChatFind(t, kb, func(f map[string]string) bool { return f["a"] == a && f["t"] == control })
		if !ok {
			t.Fatalf("missing button %s/%s", a, control)
		}
		settings.pressRaw(settingsPrivateChat(owner), owner, ownerMenu, btn.CallbackData)
	}
	tapOwner("tg", settingsChatControlSwitch)
	_, kb := settings.lastEdit(owner.Id, ownerMenu)
	yesBtn, ok := settingsChatFind(t, kb, func(f map[string]string) bool { return f["a"] == settingsActChatYes })
	if !ok {
		t.Fatal("missing conversations Yes button")
	}
	settings.pressRaw(settingsPrivateChat(owner), owner, ownerMenu, yesBtn.CallbackData)
	tapOwner("tg", settingsChatControlLog)

	// 2. Admin enables Summaries on Remembers (pm), then opens Lorebook (lb) and adds an entry with title, content, and key.
	pm := settingsListOpenMenuPage(listEnv, settings.chat, admin, settingsPagePresence)
	persBtn, ok := pm.markedButton("settings_btn_pr_personality")
	if !ok {
		t.Fatal("missing settings_btn_pr_personality")
	}
	pm.tap(persBtn)
	remBtn, ok := pm.markedButton("settings_btn_pf_remembers")
	if !ok {
		t.Fatal("missing settings_btn_pf_remembers")
	}
	pm.tap(remBtn)
	_, pmKB := pm.last()
	sumBtn, ok := settingsChatFind(t, pmKB, func(f map[string]string) bool {
		return f["a"] == settingsActToggle && f["t"] == settingsPresenceControlSummaries
	})
	if !ok {
		t.Fatal("missing Summaries toggle on Remembers")
	}
	pm.tap(sumBtn)
	if !settingsPresenceStored(t, settings.chat.Id).SummariesEnabled {
		t.Fatal("Summaries toggle did not persist")
	}

	lb := settingsListOpenMenuPage(listEnv, settings.chat, admin, settingsPageLorebook)
	addBtn, ok := lb.markedButton("settings_btn_lb_add")
	if !ok {
		t.Fatal("missing settings_btn_lb_add")
	}
	lb.tap(addBtn)
	before := len(settings.fake.sentTo(admin.Id))
	settingsListDoorSay(listEnv, admin, "Shelter")
	settingsListDoorReply(t, listEnv, admin, before, "settings_lb_wait_content")
	before = len(settings.fake.sentTo(admin.Id))
	settingsListDoorSay(listEnv, admin, "Old bunker under the north pine.")
	settingsListDoorReply(t, listEnv, admin, before, "settings_lb_saved")

	book, err := lorebook.GetFresh(ctx, settings.chat.Id)
	if err != nil || len(book.Entries) != 1 {
		t.Fatalf("lorebook after typed add = %+v, err=%v", book, err)
	}
	lb.press("a", settingsLorebookActEntry, "r", fmt.Sprintf("%d", book.Entries[0].ID), "v", "1")
	lb.press("a", settingsLorebookActKeys, "r", fmt.Sprintf("%d", book.Entries[0].ID), "t", "k")
	before = len(settings.fake.sentTo(admin.Id))
	settingsListDoorSay(listEnv, admin, "bunker")
	settingsListDoorReply(t, listEnv, admin, before, "settings_lb_keys_saved")
	settingsEditWaitGone(t, settings, admin)

	// 3. Drive real chat dispatcher with real async summary worker.
	env := newChatEnvFor(t, settings.chat.Id)
	chatSwap(t, &chatCooldown, time.Millisecond)
	restoreChatPool(t)
	sumDone := make(chan struct{}, 4)
	origSumProcess := chatSummaryProcess
	chatSwap(t, &chatSummaryProcess, func(task chatSummaryTask) {
		origSumProcess(task)
		sumDone <- struct{}{}
	})

	alice, bob := env.member("Alice"), env.member("Bob")
	env.fake.setStatus(alice.Id, "member")
	env.fake.setStatus(bob.Id, "member")

	// Send 60 member messages in topic 3 (message #12 holds a line we will later /aiforget).
	env.provider.script(chatAnswerText(`{"summary":"Two members discussed Friday camp plans in topic 3."}`))
	var forgottenTarget *gotgbot.Message
	for i := 1; i <= 60; i++ {
		sender := alice
		if i%2 == 0 && i != 12 {
			sender = bob
		}
		text := fmt.Sprintf("topic three plan note %02d", i)
		if i == 12 {
			text = "secret draft message twelve to forget"
		}
		m := env.message(sender, text)
		m.IsTopicMessage = true
		m.MessageThreadId = 3
		if i == 12 {
			forgottenTarget = m
		}
		env.deliver(m)
	}
	select {
	case <-sumDone:
	case <-time.After(3 * time.Second):
		t.Fatal("summary worker did not finish after 60 messages")
	}

	gotSum, err := topicsummary.Get(ctx, env.chatID, 3)
	if err != nil || !strings.Contains(gotSum.Text, "Friday camp plans") {
		t.Fatalf("topic 3 summary = %+v, err=%v", gotSum, err)
	}

	// Second replica gate in the same cooldown window sees false.
	if chatSummaryGate(ctx, env.rc, env.chatID, 3) {
		t.Fatal("second replica summary gate opened during 30m cooldown")
	}

	// Mention in topic 3 carries the summary in Background AND lorebook entry when triggered by "bunker".
	env.mr.FastForward(time.Second)
	env.provider.script(chatAnswerText("Checking the bunker notes now."))
	q := env.mention(bob, "Can we meet at the bunker on Friday?")
	q.IsTopicMessage = true
	q.MessageThreadId = 3
	env.deliver(q)
	calls := env.provider.calls()
	lastReq := calls[len(calls)-1]
	if !strings.Contains(lastReq.Background, "Friday camp plans") {
		t.Errorf("reply Background missing topic 3 summary:\n%s", lastReq.Background)
	}
	if !strings.Contains(lastReq.User, "Old bunker under the north pine.") {
		t.Errorf("reply User missing triggered lorebook entry:\n%s", lastReq.User)
	}

	// 4. /aiforget removes message #12, clears topic 3 summary, and next summary run's input lacks it.
	aiforgetCmd := env.commandMessage(alice, "/aiforget", forgottenTarget)
	aiforgetCmd.IsTopicMessage = true
	aiforgetCmd.MessageThreadId = 3
	env.deliver(aiforgetCmd)
	if cleared, _ := topicsummary.Get(ctx, env.chatID, 3); cleared.Text != "" {
		t.Fatalf("/aiforget did not clear topic 3 summary: %+v", cleared)
	}

	env.mr.FastForward(chatSummaryCooldown + time.Minute)
	env.provider.script(chatAnswerText(`{"summary":"Members finalized topic 3 arrangements."}`))
	for i := 61; i <= 120; i++ {
		m := env.message(bob, fmt.Sprintf("second wave message %03d", i))
		m.IsTopicMessage = true
		m.MessageThreadId = 3
		env.deliver(m)
	}
	select {
	case <-sumDone:
	case <-time.After(3 * time.Second):
		t.Fatal("second summary run did not finish")
	}
	afterRebuild := env.provider.calls()
	rebuildReq := afterRebuild[len(afterRebuild)-1]
	if strings.Contains(rebuildReq.User, "secret draft message twelve to forget") {
		t.Errorf("rebuilt summary input still held /aiforget message:\n%s", rebuildReq.User)
	}
	if !strings.Contains(rebuildReq.User, "second wave message") {
		t.Errorf("rebuilt summary input missing new wave:\n%s", rebuildReq.User)
	}

	// 5. /forgetme deletes Alice's log lines and clears summaries.
	forgetMsg := env.commandMessage(alice, "/forgetme", nil)
	env.deliver(forgetMsg)
	entries, err := chatLogSince(ctx, env.rc, env.chatID, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.UserID == alice.Id {
			t.Fatalf("/forgetme left Alice's log entry %+v", entry)
		}
	}
	if sumAfter, _ := topicsummary.Get(ctx, env.chatID, 3); sumAfter.Text != "" {
		t.Fatalf("/forgetme did not clear summaries: %+v", sumAfter)
	}
}
