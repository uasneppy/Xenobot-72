//go:build testtools

package modules

import (
	"context"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/aispam"
	"github.com/uasneppy/Xenobot-72/xenobot/db/raiddetection"
)

// An admin's hand is no evidence of a raid, so the join counter leaves such a member out. The picture
// switch and the filter's newcomer test are about everyone who joined, so they see that member too.
func TestAdminAddedMembersAreNewToThePictureCheck(t *testing.T) {
	joins := map[string]func(env *raidAIImageEnv, guest gotgbot.User){
		"added by an admin": func(env *raidAIImageEnv, guest gotgbot.User) {
			env.join(guest, env.admin, "")
		},
		"added by an admin, service message": func(env *raidAIImageEnv, guest gotgbot.User) {
			env.serviceJoin(env.admin, nil, guest)
		},
		"join request approved by an admin": func(env *raidAIImageEnv, guest gotgbot.User) {
			env.memberUpdate(env.admin, gotgbot.ChatMemberLeft{User: guest}, gotgbot.ChatMemberMember{User: guest}, true)
			env.serviceJoin(guest, nil, guest)
		},
	}
	for name, join := range joins {
		t.Run(name, func(t *testing.T) {
			env := newPictureEnv(t)
			pictureSwitches(t, env.chat.Id, true, true)
			guest := env.newJoiner("Guest")
			join(env, guest)

			if env.raidCounted(guest.Id) {
				t.Error("the surge counter holds an account an admin let in")
			}
			if !aispamSenderNew(context.Background(), env.chat.Id, guest.Id) {
				t.Error("aispamSenderNew = false for a member who joined just now")
			}
			env.sendMedia(guest, gotgbot.Message{Photo: photoNamed("arrived-" + guest.FirstName + name)})
			env.settleAI()
			if got := len(env.deletedIDs()); got != 1 {
				t.Errorf("deleted = %d, want 1", got)
			}
			env.wantVerdictItems(0)
		})
	}

	t.Run("the filter alone, every raid trigger off", func(t *testing.T) {
		env := newPictureEnv(t)
		pictureSwitches(t, env.chat.Id, true, false)
		raidTriggersOff(t, env.chat.Id)
		guest := env.newJoiner("Guest")
		env.join(guest, env.admin, "")
		if !aispamSenderNew(context.Background(), env.chat.Id, guest.Id) {
			t.Error("aispamSenderNew = false for a member who joined just now")
		}
		if env.raidCounted(guest.Id) {
			t.Error("the surge counter holds an account an admin let in")
		}
	})

	t.Run("nothing is noted with the filter off", func(t *testing.T) {
		env := newPictureEnv(t)
		if err := aispam.SetMode(context.Background(), env.chat.Id, aispam.ModeOff); err != nil {
			t.Fatalf("SetMode: %v", err)
		}
		guest := env.newJoiner("Guest")
		env.join(guest, env.admin, "")
		if env.redis.Exists(raidKey(env.chat.Id, "arrived")) {
			t.Error("the arrivals list was written with the filter off")
		}
	})
}

func raidTriggersOff(t *testing.T, chatID int64) {
	t.Helper()
	for _, err := range []error{
		raiddetection.SetJoinEnabled(chatID, false),
		raiddetection.SetFloodEnabled(chatID, false),
		raiddetection.SetAIEnabled(chatID, false),
	} {
		if err != nil {
			t.Fatalf("switch a raid trigger off: %v", err)
		}
	}
}
