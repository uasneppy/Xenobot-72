//go:build testtools

package modules

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/knowledgebase"
	"github.com/uasneppy/Xenobot-72/xenobot/db/recall"
)

func TestRecallEndToEnd(t *testing.T) {
	withChatProviders(t, true, true, true)
	settings := settingsChatEnv(t)
	listEnv := &settingsListEnv{settingsEnv: settings}
	owner := settings.newOwner(settings.chat)
	admin := gotgbot.User{Id: owner.Id + 778, FirstName: "Moderator", Username: "mod_recall_e2e"}
	settings.setAdminsAllowed(settings.chat.Id, true)
	listEditAdmin(settings, settings.chat, admin, true)
	ctx := context.Background()
	t.Cleanup(func() {
		settingsLorebookClearWait(t, listEnv, admin.Id)
		_ = recall.DeleteChat(ctx, settings.chat.Id)
		_ = knowledgebase.DeleteChat(ctx, settings.chat.Id)
	})

	// The embed lane is instrumented before any pool exists; its worker reads the
	// settings env's Redis until the chat env swaps the client (step 3).
	embedDone := make(chan struct{}, 16)
	embedCalls := 0
	chatRecallStubEmbed(t, &embedCalls, nil, nil)
	origEmbedProcess := chatEmbedProcess
	chatSwap(t, &chatEmbedProcess, func(task chatEmbedTask) {
		origEmbedProcess(task)
		embedDone <- struct{}{}
	})
	// The embed worker reaches Redis through the cache layer's client, which the settings
	// env registered; the chat env's swap takes over from step 3 on.
	waitSignal := func(ch chan struct{}, what string) {
		t.Helper()
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s worker did not finish", what)
		}
	}
	drainSignals := func(ch chan struct{}) {
		for {
			select {
			case <-ch:
			default:
				return
			}
		}
	}

	// 1. The owner turns on Conversations, Message log, Long-term recall and Describe
	// pictures from the drawn Conversations-page buttons.
	ownerMenu := settingsChatOpenPrivate(t, settings, owner)
	tapOwner := func(control string) {
		t.Helper()
		_, kb := settings.lastEdit(owner.Id, ownerMenu)
		btn, ok := settingsChatFind(t, kb, func(f map[string]string) bool {
			return f["a"] == settingsActToggle && f["t"] == control
		})
		if !ok {
			t.Fatalf("missing toggle %s", control)
		}
		settings.pressRaw(settingsPrivateChat(owner), owner, ownerMenu, btn.CallbackData)
	}
	tapOwner(settingsChatControlSwitch)
	_, kb := settings.lastEdit(owner.Id, ownerMenu)
	yesBtn, ok := settingsChatFind(t, kb, func(f map[string]string) bool { return f["a"] == settingsActChatYes })
	if !ok {
		t.Fatal("missing conversations Yes button")
	}
	settings.pressRaw(settingsPrivateChat(owner), owner, ownerMenu, yesBtn.CallbackData)
	tapOwner(settingsChatControlLog)
	tapOwner(settingsChatControlRecall)
	tapOwner(settingsChatControlCaptions)
	if stored := settingsChatStored(t, settings.chat.Id); !stored.Enabled || !stored.LogEnabled || !stored.RecallEnabled || !stored.CaptionsEnabled {
		t.Fatalf("owner switches stored = %+v", stored)
	}

	// 2. The admin adds a knowledge document through the Knowledge page door; the
	// embed lane stores its chunk embedding.
	lb := settingsListOpenMenuPage(listEnv, settings.chat, admin, settingsPageLorebook)
	kbBtn, ok := lb.markedButton("settings_btn_lb_knowledge")
	if !ok {
		t.Fatal("Lorebook page lacks the Knowledge button")
	}
	lb.tap(kbBtn)
	addBtn, ok := lb.markedButton("settings_btn_kb_add")
	if !ok {
		t.Fatal("Knowledge page lacks its Add button")
	}
	lb.tap(addBtn)
	before := len(settings.fake.sentTo(admin.Id))
	settingsListDoorSay(listEnv, admin, "Bunker gate code\nThe bunker gate code is 4419, on the north door.")
	settingsListDoorReply(t, listEnv, admin, before, "settings_kb_saved")
	settingsEditWaitGone(t, settings, admin)
	waitSignal(embedDone, "embed")
	if docs, err := knowledgebase.List(ctx, settings.chat.Id); err != nil || len(docs) != 1 {
		t.Fatalf("docs after typed add = %+v, %v", docs, err)
	}
	if got, err := knowledgebase.Candidates(ctx, settings.chat.Id); err != nil || len(got) != 1 {
		t.Fatalf("embedded knowledge chunks = %+v, %v", got, err)
	}
	drainSignals(embedDone)

	// 3. The chat dispatcher environment over the same group, the caption lane
	// instrumented, on a fresh pool (its Redis is the chat env's).
	env := newChatEnvFor(t, settings.chat.Id)
	chatSwap(t, &chatCooldown, time.Millisecond)
	chatCaptionStubDownload(t)
	captionDone := make(chan struct{}, 4)
	origCaptionProcess := chatCaptionProcess
	chatSwap(t, &chatCaptionProcess, func(task chatCaptionTask) {
		origCaptionProcess(task)
		captionDone <- struct{}{}
	})
	restoreChatPool(t)

	// 4. Real member messages in topic 3 fill a recall chunk through the log watcher
	// and the real embed worker.
	alice, bob := env.member("Alice"), env.member("Bob")
	env.fake.setStatus(alice.Id, "member")
	env.fake.setStatus(bob.Id, "member")
	var forgottenTarget *gotgbot.Message
	for i := 1; i <= 6; i++ {
		sender := alice
		if i%2 == 0 && i != 2 {
			sender = bob
		}
		text := fmt.Sprintf("topic three plan note %02d about the bunker gate and the saturday meetup for everyone", i)
		m := env.message(sender, text)
		m.IsTopicMessage = true
		m.MessageThreadId = 3
		if i == 2 {
			forgottenTarget = m
		}
		env.deliver(m)
	}
	waitSignal(embedDone, "embed")
	stored, err := recall.Candidates(ctx, env.chatID, 10)
	if err != nil || len(stored) == 0 || !strings.Contains(stored[0].Text, "topic three plan note 01") {
		t.Fatalf("stored chunks = %+v, %v", stored, err)
	}

	// 5. A logged photo gets its description rewritten into the log tag.
	env.provider.script(chatAnswerText(`{"caption": "a cat asleep on a mat"}`))
	photo := env.message(alice, "")
	photo.Caption = "my cat"
	photo.Photo = []gotgbot.PhotoSize{{FileId: "f", FileUniqueId: "u", Width: 90, Height: 90, FileSize: 100}}
	env.deliver(photo)
	waitSignal(captionDone, "caption")
	entry, found, err := chatLogEntryAt(ctx, env.rc, env.chatID, photo.MessageId)
	if err != nil || !found || entry.Media != "[photo: a cat asleep on a mat]" {
		t.Fatalf("captioned entry = %+v found=%v err=%v", entry, found, err)
	}

	// 6. A reply about the gate carries both the recall chunk and the knowledge chunk.
	env.mr.FastForward(time.Second)
	env.provider.script(chatAnswerText("The gate code is in the documents."))
	q := env.mention(bob, "what is the bunker gate code?")
	q.IsTopicMessage = true
	q.MessageThreadId = 3
	env.deliver(q)
	calls := env.provider.calls()
	lastReq := calls[len(calls)-1]
	if !strings.Contains(lastReq.User, "[Older messages from this group that may be related") ||
		!strings.Contains(lastReq.User, "topic three plan note 01") {
		t.Errorf("reply User missing the recall section:\n%s", lastReq.User)
	}
	if !strings.Contains(lastReq.User, "[From the group's documents") ||
		!strings.Contains(lastReq.User, "gate code is 4419") {
		t.Errorf("reply User missing the knowledge section:\n%s", lastReq.User)
	}

	// 7. /aiforget removes message 2 and every chunk holding it.
	aiforgetCmd := env.commandMessage(alice, "/aiforget", forgottenTarget)
	aiforgetCmd.IsTopicMessage = true
	aiforgetCmd.MessageThreadId = 3
	env.deliver(aiforgetCmd)
	if got := env.sends(); len(got) == 0 || got[len(got)-1] != chatCanned(t, "chat_aiforget_done") {
		t.Fatalf("/aiforget answered %q, want chat_aiforget_done last (target %d)", got, forgottenTarget.MessageId)
	}
	for _, c := range chatRecallStored(t, env) {
		for _, id := range c.MsgIDs {
			if id == forgottenTarget.MessageId {
				t.Fatalf("/aiforget left chunk %+v holding the forgotten message", c)
			}
		}
	}

	// 8. /forgetme removes Alice's remaining chunks whole.
	forgetMsg := env.commandMessage(alice, "/forgetme", nil)
	env.deliver(forgetMsg)
	for _, c := range chatRecallStored(t, env) {
		for _, uid := range c.UserIDs {
			if uid == alice.Id {
				t.Fatalf("/forgetme left Alice's chunk %+v", c)
			}
		}
	}

	// 9. Recall off deletes the chunks but keeps the documents; Conversations off
	// deletes the documents too.
	insertRecallChunk(t, env.chatID, 10, []int64{10}, "Bob: still here", nil)
	if r := applyChatRecall(ctx, env.chatID, false, owner.Id); r.Outcome != chatApplied {
		t.Fatalf("recall off = %+v", r)
	}
	if got := chatRecallStored(t, env); len(got) != 0 {
		t.Fatalf("chunks after recall off = %+v", got)
	}
	if docs, _ := knowledgebase.List(ctx, env.chatID); len(docs) != 1 {
		t.Fatalf("docs after recall off = %+v, want kept", docs)
	}
	if r := applyChatEnabled(ctx, env.chatID, false, owner.Id); r.Outcome != chatApplied {
		t.Fatalf("conversations off = %+v", r)
	}
	if docs, _ := knowledgebase.List(ctx, env.chatID); len(docs) != 0 {
		t.Fatalf("docs after conversations off = %+v, want deleted", docs)
	}
}
