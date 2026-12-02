//go:build testtools

package modules

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
)

// showsUpArchiveTarget is the archive destination of the Phase 39 reaction tests.
const showsUpArchiveTarget int64 = -100999000339

// showsUpArchiveSettings serves presence settings with the archive on and linked (threshold 5, every non-hostile
// emoji counted) and the three command switches as given.
func showsUpArchiveSettings(t *testing.T, translate, remind, highlight bool) {
	t.Helper()
	chatSwap(t, &presenceSettingsGet, func(context.Context, int64) (presence.Settings, error) {
		return presence.Settings{
			ArchiveEnabled:   true,
			ArchiveChatID:    showsUpArchiveTarget,
			ArchiveThreshold: 5,
			ArchiveEmojiMode: presence.ArchiveEmojiModeAll,
			ArchiveDelivery:  presence.ArchiveDeliveryCopy,
			ReactTranslate:   translate,
			ReactRemind:      remind,
			ReactHighlight:   highlight,
		}, nil
	})
}

// showsUpAdmins makes presenceIsAdmin answer true for exactly the given user IDs.
func showsUpAdmins(t *testing.T, ids ...int64) {
	t.Helper()
	chatSwap(t, &presenceIsAdmin, func(_ *gotgbot.Bot, _ int64, userID int64) bool {
		for _, id := range ids {
			if id == userID {
				return true
			}
		}
		return false
	})
}

// showsUpArchiveChat is a fresh supergroup whose archive rows are removed after the test.
func showsUpArchiveChat(t *testing.T) gotgbot.Chat {
	t.Helper()
	chatID := uniqueModuleChatID()
	presenceArchiveCleanup(t, chatID)
	return gotgbot.Chat{Id: chatID, Type: "supergroup", Title: "Lab"}
}

// showsUpReactAs delivers one reaction update with an explicit actor chat (an anonymous admin when it is the group).
func showsUpReactAs(env *archiveReactionEnv, chat gotgbot.Chat, msgID int64, actor *gotgbot.Chat, emojis ...string) {
	env.t.Helper()
	upd := &gotgbot.Update{
		UpdateId: env.nextUpdate.Add(1),
		MessageReaction: &gotgbot.MessageReactionUpdated{
			Chat:        chat,
			MessageId:   msgID,
			ActorChat:   actor,
			NewReaction: emojiReactions(emojis...),
		},
	}
	if err := env.dispatcher.ProcessUpdate(env.bot, upd, nil); err != nil {
		env.t.Fatalf("ProcessUpdate: %v", err)
	}
}

func TestShowsUpDispatchOrder(t *testing.T) {
	t.Run("an anonymous admin highlights before the anonymous return", func(t *testing.T) {
		env := newArchiveReactionEnv(t)
		chat := showsUpArchiveChat(t)
		showsUpArchiveSettings(t, false, false, true)
		showsUpAdmins(t)

		showsUpReactAs(env, chat, 71, &chat, showsUpCmdHighlight)
		copies := env.callsFor("copyMessage")
		if len(copies) != 1 || copies[0].Params["chat_id"] != "-100999000339" {
			t.Fatalf("copyMessage = %+v, want one copy to the archive", copies)
		}
		// A linked channel posting a reaction is not an admin of the group.
		showsUpReactAs(env, chat, 72, &gotgbot.Chat{Id: chat.Id - 1, Type: "channel"}, showsUpCmdHighlight)
		if got := len(env.callsFor("copyMessage")); got != 1 {
			t.Fatalf("a channel's reaction archived: copies = %d, want 1", got)
		}
	})

	t.Run("the highlight claims before the vote path counts the reaction", func(t *testing.T) {
		env := newArchiveReactionEnv(t)
		chat := showsUpArchiveChat(t)
		showsUpArchiveSettings(t, false, false, true)
		const adminID int64 = 7101
		showsUpAdmins(t, adminID)
		var mu sync.Mutex
		var setSizes []int64
		chatSwap(t, &presenceArchiveClaim, func(ctx context.Context, cid, mid int64) (bool, error) {
			n, _ := env.rc.SCard(ctx, presenceArchiveUsersKey(cid, mid)).Result()
			mu.Lock()
			setSizes = append(setSizes, n)
			mu.Unlock()
			return presence.TryClaimArchived(ctx, cid, mid)
		})

		env.react(chat, 73, &gotgbot.User{Id: adminID, FirstName: "Admin"}, nil, []string{showsUpCmdHighlight})
		mu.Lock()
		defer mu.Unlock()
		if len(setSizes) != 1 || setSizes[0] != 0 {
			t.Fatalf("archive set sizes at claim = %v, want [0]: the vote path ran before the highlight", setSizes)
		}
		if got := len(env.callsFor("copyMessage")); got != 1 {
			t.Fatalf("copies = %d, want 1", got)
		}
		if n, _ := env.rc.SCard(context.Background(), presenceArchiveUsersKey(chat.Id, 73)).Result(); n != 1 {
			t.Fatalf("archive set after the highlight = %d, want 1 (an admin's 🏆 is still counted as a vote)", n)
		}
	})
}

func TestShowsUpExclusions(t *testing.T) {
	const msgID int64 = 801
	consensusOn := func(t *testing.T, on bool) {
		t.Helper()
		chatSwap(t, &presenceSettingsGet, func(context.Context, int64) (presence.Settings, error) {
			return presence.Settings{
				ConsensusEnabled:   true,
				ConsensusThreshold: 3,
				ReactTranslate:     on,
				ReactRemind:        on,
				ReactHighlight:     on,
			}, nil
		})
	}
	react := func(env *presenceReactionTestEnv, chat gotgbot.Chat, uid int64, emoji string) {
		env.dispatchReaction(&gotgbot.MessageReactionUpdated{
			Chat:        chat,
			MessageId:   msgID,
			User:        &gotgbot.User{Id: uid, FirstName: "Member"},
			NewReaction: emojiReactions(emoji),
		})
	}

	t.Run("consensus never mirrors a command emoji while its switch is on", func(t *testing.T) {
		chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup"}
		env := newPresenceReactionEnv(t, chat.Id)
		consensusOn(t, true)
		for i, emoji := range []string{showsUpCmdTranslate, showsUpCmdRemind, showsUpCmdHighlight} {
			for uid := int64(1); uid <= 3; uid++ {
				react(env, chat, int64(i*10)+uid, emoji)
			}
			if env.mr.Exists(presenceConsensusUsersKey(chat.Id, msgID, emoji)) {
				t.Fatalf("%s was counted for consensus while its switch is on", emoji)
			}
		}
		if got := len(env.callsFor("setMessageReaction")); got != 0 {
			t.Fatalf("setMessageReaction = %d, want 0", got)
		}
		for uid := int64(41); uid <= 43; uid++ {
			react(env, chat, uid, "🔥")
		}
		sets := env.callsFor("setMessageReaction")
		if len(sets) != 1 || !strings.Contains(sets[0].Params["reaction"], "🔥") {
			t.Fatalf("setMessageReaction = %+v, want one 🔥 mirror", sets)
		}
	})

	t.Run("with the switches off a command emoji is mirrored as before", func(t *testing.T) {
		chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup"}
		env := newPresenceReactionEnv(t, chat.Id)
		consensusOn(t, false)
		for uid := int64(1); uid <= 3; uid++ {
			react(env, chat, uid, showsUpCmdTranslate)
		}
		sets := env.callsFor("setMessageReaction")
		if len(sets) != 1 || !strings.Contains(sets[0].Params["reaction"], showsUpCmdTranslate) {
			t.Fatalf("setMessageReaction = %+v, want one 🤓 mirror", sets)
		}
	})

	t.Run("the consensus retry drops a command emoji switched on meanwhile", func(t *testing.T) {
		chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup"}
		env := newPresenceReactionEnv(t, chat.Id)
		if err := env.rc.SAdd(context.Background(), presenceConsensusUsersKey(chat.Id, msgID, showsUpCmdRemind), "1", "2", "3").Err(); err != nil {
			t.Fatal(err)
		}
		consensusOn(t, true)
		presenceConsensusRetry(env.bot, chat.Id, msgID, []string{showsUpCmdRemind}, 3, 1)
		if got := len(env.callsFor("setMessageReaction")); got != 0 {
			t.Fatalf("the retry mirrored 🫡 while its switch is on: %d calls", got)
		}
		consensusOn(t, false)
		presenceConsensusRetry(env.bot, chat.Id, msgID, []string{showsUpCmdRemind}, 3, 1)
		if got := len(env.callsFor("setMessageReaction")); got != 1 {
			t.Fatalf("with the switch off the retry mirrors: %d calls, want 1", got)
		}
	})

	t.Run("the archive count skips 🤓 and 🫡 but a member's 🏆 stays a vote", func(t *testing.T) {
		env := newArchiveReactionEnv(t)
		chat := showsUpArchiveChat(t)
		showsUpArchiveSettings(t, true, true, true)
		showsUpAdmins(t)
		for uid := int64(1); uid <= 5; uid++ {
			env.react(chat, msgID, &gotgbot.User{Id: 500 + uid, FirstName: "M"}, nil, []string{showsUpCmdTranslate, showsUpCmdRemind})
		}
		if env.mr.Exists(presenceArchiveUsersKey(chat.Id, msgID)) || len(env.callsFor("copyMessage")) != 0 {
			t.Fatal("🤓 and 🫡 were counted as archive votes while their switches are on")
		}
		for uid := int64(1); uid <= 5; uid++ {
			env.react(chat, msgID, &gotgbot.User{Id: 600 + uid, FirstName: "M"}, nil, []string{showsUpCmdHighlight})
		}
		if got := len(env.callsFor("copyMessage")); got != 1 {
			t.Fatalf("five members' 🏆: copies = %d, want 1 (the vote path)", got)
		}

		showsUpArchiveSettings(t, false, false, true)
		for uid := int64(1); uid <= 5; uid++ {
			env.react(chat, msgID+1, &gotgbot.User{Id: 700 + uid, FirstName: "M"}, nil, []string{showsUpCmdTranslate})
		}
		if got := len(env.callsFor("copyMessage")); got != 2 {
			t.Fatalf("with translate off five members' 🤓: copies = %d, want 2", got)
		}
	})

	t.Run("the AI reaction palette leaves out a command emoji while its switch is on", func(t *testing.T) {
		env := newChatReactEnv(t)
		env.mu.Lock()
		env.presSettings.ReactTranslate = true
		env.presSettings.ReactRemind = true
		env.presSettings.ReactHighlight = true
		env.mu.Unlock()
		env.provider.script(chatAnswerText(`{"emoji":"🤓"}`), chatAnswerText(`{"emoji":"🤓"}`))

		env.deliver(env.message(env.member("Alice"), "shipped the release!"))
		calls := env.provider.calls()
		if len(calls) != 1 {
			t.Fatalf("provider calls = %d, want 1", len(calls))
		}
		for _, emoji := range []string{showsUpCmdTranslate, showsUpCmdRemind, showsUpCmdHighlight} {
			if strings.Contains(calls[0].Dynamic, emoji) {
				t.Fatalf("the palette offered %s while its switch is on", emoji)
			}
		}
		if !strings.Contains(calls[0].Dynamic, "🔥") {
			t.Fatal("the palette lost an emoji that is no command")
		}
		if got := len(env.callsFor("setMessageReaction")); got != 0 {
			t.Fatalf("the bot reacted with a command emoji: %d calls", got)
		}

		env.mu.Lock()
		env.presSettings.ReactTranslate = false
		env.presSettings.ReactRemind = false
		env.presSettings.ReactHighlight = false
		env.mu.Unlock()
		env.deliver(env.message(env.member("Bob"), "the second release shipped too!"))
		calls = env.provider.calls()
		if len(calls) != 2 || !strings.Contains(calls[1].Dynamic, showsUpCmdTranslate) {
			t.Fatalf("with the switches off the palette offers 🤓: %d calls", len(calls))
		}
		sets := env.callsFor("setMessageReaction")
		if len(sets) != 1 || !strings.Contains(sets[0].Params["reaction"], showsUpCmdTranslate) {
			t.Fatalf("setMessageReaction = %+v, want one 🤓", sets)
		}
	})
}

func TestShowsUpHighlight(t *testing.T) {
	const adminID, memberID int64 = 7201, 7202
	admin := &gotgbot.User{Id: adminID, FirstName: "Admin"}

	t.Run("an admin's 🏆 archives the message once", func(t *testing.T) {
		env := newArchiveReactionEnv(t)
		chat := showsUpArchiveChat(t)
		showsUpArchiveSettings(t, false, false, true)
		showsUpAdmins(t, adminID, adminID+1)

		env.react(chat, 91, admin, nil, []string{showsUpCmdHighlight})
		copies := env.callsFor("copyMessage")
		if len(copies) != 1 || copies[0].Params["message_id"] != "91" {
			t.Fatalf("copyMessage = %+v, want one copy of message 91", copies)
		}
		env.react(chat, 91, admin, []string{showsUpCmdHighlight}, nil)
		env.react(chat, 91, admin, nil, []string{showsUpCmdHighlight})
		env.react(chat, 91, &gotgbot.User{Id: adminID + 1, FirstName: "Second"}, nil, []string{showsUpCmdHighlight})
		if got := len(env.callsFor("copyMessage")); got != 1 {
			t.Fatalf("a second 🏆 archived again: copies = %d, want 1", got)
		}
		// A Redis flush leaves the durable claim: another replica's 🏆 does not archive again.
		env.mr.FlushAll()
		env.react(chat, 91, admin, []string{showsUpCmdHighlight}, nil)
		env.react(chat, 91, admin, nil, []string{showsUpCmdHighlight})
		if got := len(env.callsFor("copyMessage")); got != 1 {
			t.Fatalf("after a Redis flush: copies = %d, want 1", got)
		}
	})

	t.Run("a member's 🏆 is a vote and Highlight off makes an admin's one too", func(t *testing.T) {
		env := newArchiveReactionEnv(t)
		chat := showsUpArchiveChat(t)
		showsUpArchiveSettings(t, false, false, true)
		showsUpAdmins(t, adminID)

		env.react(chat, 92, &gotgbot.User{Id: memberID, FirstName: "Member"}, nil, []string{showsUpCmdHighlight})
		if n, _ := env.rc.SCard(context.Background(), presenceArchiveUsersKey(chat.Id, 92)).Result(); n != 1 || len(env.callsFor("copyMessage")) != 0 {
			t.Fatalf("a member's 🏆: votes = %d, copies = %d; want 1 and 0", n, len(env.callsFor("copyMessage")))
		}
		showsUpArchiveSettings(t, false, false, false)
		env.react(chat, 93, admin, nil, []string{showsUpCmdHighlight})
		if got := len(env.callsFor("copyMessage")); got != 0 {
			t.Fatalf("Highlight off: an admin's 🏆 archived (%d copies)", got)
		}
	})

	t.Run("a failure that may pass gives the claim back and a refusal keeps it", func(t *testing.T) {
		env := newArchiveReactionEnv(t)
		chat := showsUpArchiveChat(t)
		showsUpArchiveSettings(t, false, false, true)
		showsUpAdmins(t, adminID)

		env.mu.Lock()
		env.copyCode, env.copyDesc = 502, "Bad Gateway"
		env.mu.Unlock()
		env.react(chat, 94, admin, nil, []string{showsUpCmdHighlight})
		if env.mr.Exists(presenceArchiveDoneKey(chat.Id, 94)) {
			t.Fatal("a 502 left the latch behind")
		}
		env.mu.Lock()
		env.copyCode = 0
		env.mu.Unlock()
		env.react(chat, 94, admin, []string{showsUpCmdHighlight}, nil)
		env.react(chat, 94, admin, nil, []string{showsUpCmdHighlight})
		if got := len(env.callsFor("copyMessage")); got != 2 {
			t.Fatalf("after a 502 the next 🏆 delivers: copy calls = %d, want 2", got)
		}

		env.mu.Lock()
		env.copyCode, env.copyDesc = 400, "Bad Request: message to copy not found"
		env.mu.Unlock()
		env.react(chat, 95, admin, nil, []string{showsUpCmdHighlight})
		env.react(chat, 95, admin, []string{showsUpCmdHighlight}, nil)
		env.react(chat, 95, admin, nil, []string{showsUpCmdHighlight})
		if got := len(env.callsFor("copyMessage")); got != 3 {
			t.Fatalf("after a 400 the claim stays: copy calls = %d, want 3", got)
		}
	})

	t.Run("no archive, a Staff Group destination or a lockdown archives nothing", func(t *testing.T) {
		env := newArchiveReactionEnv(t)
		chat := showsUpArchiveChat(t)
		showsUpAdmins(t, adminID)

		chatSwap(t, &presenceSettingsGet, func(context.Context, int64) (presence.Settings, error) {
			return presence.Settings{ArchiveEnabled: true, ReactHighlight: true}, nil
		})
		env.react(chat, 96, admin, nil, []string{showsUpCmdHighlight})

		showsUpArchiveSettings(t, false, false, true)
		chatSwap(t, &presenceStaffLookup, func(id int64) *models.StaffGroup {
			if id == showsUpArchiveTarget {
				return &models.StaffGroup{ChatID: id}
			}
			return nil
		})
		env.react(chat, 97, admin, nil, []string{showsUpCmdHighlight})

		chatSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return nil })
		chatSwap(t, &presenceLockdownLookup, func(int64) (*models.ChatLockdown, error) {
			return &models.ChatLockdown{ChatID: chat.Id, State: models.LockdownStateActive}, nil
		})
		env.react(chat, 98, admin, nil, []string{showsUpCmdHighlight})
		chatSwap(t, &presenceLockdownLookup, func(int64) (*models.ChatLockdown, error) {
			return nil, context.DeadlineExceeded
		})
		env.react(chat, 99, admin, nil, []string{showsUpCmdHighlight})

		if got := len(env.callsFor("copyMessage")); got != 0 {
			t.Fatalf("copies = %d, want 0", got)
		}
		for _, msg := range []int64{98, 99} {
			if env.mr.Exists(presenceArchiveDoneKey(chat.Id, msg)) {
				t.Fatalf("a lockdown burned the latch of message %d", msg)
			}
		}
	})
}
