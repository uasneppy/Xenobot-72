//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db/backup"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lockdown"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
)

// keysOf are the stored names or texts ("name", "text") of a group.
func (m *memberLog) keysOf(kind string, chatID int64) []string {
	var out []string
	for _, k := range m.keys() {
		if strings.HasPrefix(k, "xenobot:log:"+kind+":{"+strconv.FormatInt(chatID, 10)+"}:") {
			out = append(out, k)
		}
	}
	return out
}

func (m *memberLog) wantStored(chatID int64, names, texts int) {
	m.t.Helper()
	raidPosts.wait()
	if n, x := len(m.keysOf("name", chatID)), len(m.keysOf("text", chatID)); n != names || x != texts {
		m.t.Fatalf("stored: %d names and %d texts, want %d and %d: %v", n, x, names, texts, m.keys())
	}
}

func TestLogTurningOffDeletesWhatIsStored(t *testing.T) {
	m := newMemberLog(t)
	other := m.chat
	other.Id = uniqueModuleChatID()
	m.addChat(&other)
	for _, category := range []string{logchannels.CategoryNames, logchannels.CategoryMessages} {
		if err := logchannels.SetCategory(other.Id, category, true); err != nil {
			t.Fatal(err)
		}
	}
	u, v := logTestUser("One"), logTestUser("Two")
	fill := func() {
		m.categories(true, true)
		m.say(u, nil)
		m.say(v, nil)
		m.say(u, func(msg *gotgbot.Message) { msg.Chat = other })
		m.wantStored(m.chat.Id, 2, 2)
		m.wantStored(other.Id, 1, 1)
	}
	kept := func() {
		t.Helper()
		m.wantStored(other.Id, 1, 1)
	}

	fill()
	// /log, /nolog and the page's buttons all write through applyLogCategory.
	applyLogCategory(context.Background(), m.chat.Id, logchannels.CategoryNames, false)
	m.wantStored(m.chat.Id, 0, 2)
	applyLogCategory(context.Background(), m.chat.Id, logchannels.CategoryMessages, false)
	m.wantStored(m.chat.Id, 0, 0)
	kept()

	// The names this replica remembers must not hide the next one.
	fill()

	if err := logchannels.Unset(m.chat.Id); err != nil {
		t.Fatal(err)
	}
	m.wantStored(m.chat.Id, 0, 0)
	kept()

	relink := func() {
		if err := logchannels.Set(m.chat.Id, m.chat.Title, m.channel); err != nil {
			t.Fatal(err)
		}
	}
	relink()
	fill()
	// An export read back from its file, as an import gets it.
	export := func() *backup.BackupFormat {
		t.Helper()
		out, err := backup.ExportChatData(m.chat.Id, m.chat.Title, 1, []string{backup.BackupModuleLogChannels})
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		var in backup.BackupFormat
		if err := json.Unmarshal(data, &in); err != nil {
			t.Fatal(err)
		}
		return &in
	}
	exported := export()
	// An import that leaves both on keeps what is stored.
	if _, err := backup.ImportChatDataReport(m.chat.Id, exported, nil); err != nil {
		t.Fatal(err)
	}
	m.wantStored(m.chat.Id, 2, 2)
	applyLogCategory(context.Background(), m.chat.Id, logchannels.CategoryMessages, false)
	raidPosts.wait()
	exported = export()
	m.categories(true, true)
	m.say(u, nil)
	m.wantStored(m.chat.Id, 2, 1)
	if _, err := backup.ImportChatDataReport(m.chat.Id, exported, nil); err != nil {
		t.Fatal(err)
	}
	m.wantStored(m.chat.Id, 2, 0)

	if err := backup.ClearChatData(m.chat.Id, []string{backup.BackupModuleLogChannels}); err != nil {
		t.Fatal(err)
	}
	m.wantStored(m.chat.Id, 0, 0)
	kept()
}

func TestLogForgetStoredJoinPost(t *testing.T) {
	m := newMemberLog(t)
	LoadChat(m.dispatcher)
	u := logTestUser("Forgetful")
	memberReqCleanup(t, []int64{m.chat.Id}, []int64{u.Id})
	key := logJoinPostKey(m.chat.Id, u.Id)
	if err := m.mr.Set(key, "{}"); err != nil {
		t.Fatal(err)
	}
	// A leave keeps it: the captcha's result may still be written into it.
	chatForgetMember(context.Background(), m.chat.Id, u.Id)
	if !m.mr.Exists(key) {
		t.Fatal("a leave dropped the join post")
	}
	m.say(u, forgetMeCommand)
	if m.mr.Exists(key) {
		t.Fatal("/forgetme kept the join post")
	}
}

func forgetMeCommand(msg *gotgbot.Message) {
	msg.Text, msg.Entities = "/forgetme", []gotgbot.MessageEntity{{Type: "bot_command", Length: 9}}
}

// A message that was on its way when the member asked to be forgotten is handled after it.
func TestLogNothingStoredAfterForget(t *testing.T) {
	m := newMemberLog(t)
	m.categories(true, true)
	m.now = time.Now()
	LoadChat(m.dispatcher)
	u := logTestUser("Racer")
	memberReqCleanup(t, []int64{m.chat.Id}, []int64{u.Id})
	m.say(u, nil)
	m.say(u, forgetMeCommand)
	m.wantStored(m.chat.Id, 0, 0)

	sent := m.now.Unix() - 30
	m.say(u, func(msg *gotgbot.Message) { msg.MessageId, msg.Date = 901, sent })
	m.wantStored(m.chat.Id, 0, 0)

	// What is sent afterwards is kept again, and this replica has not remembered the refused name.
	m.now = time.Now().Add(time.Hour)
	m.say(u, func(msg *gotgbot.Message) { msg.MessageId = 902 })
	m.wantStored(m.chat.Id, 1, 1)
}

// A group whose log alone keeps something marks a leave too, so a message sent before it and handled
// late stores no name again.
func TestLogNothingStoredAfterLeave(t *testing.T) {
	m := newMemberLog(t)
	m.categories(true, false)
	m.now = time.Now()
	u := logTestUser("Departed")
	memberReqCleanup(t, []int64{m.chat.Id}, []int64{u.Id})
	m.say(u, nil)
	m.wantStored(m.chat.Id, 1, 0)

	sent := time.Now().Unix() - 30
	chatForgetMember(context.Background(), m.chat.Id, u.Id)
	m.wantStored(m.chat.Id, 0, 0)
	m.say(u, func(msg *gotgbot.Message) { msg.MessageId, msg.Date = 901, sent })
	m.wantStored(m.chat.Id, 0, 0)

	// Nothing keeps anything of a group with no log channel, so there is nothing to mark.
	other := uniqueModuleChatID()
	chatForgetMember(context.Background(), other, u.Id)
	if m.mr.Exists(chatForgetKey(other, u.Id)) {
		t.Fatal("a marker was written")
	}
}

func TestLogLockdownBanForgetsMember(t *testing.T) {
	m := newMemberLog(t)
	m.categories(true, true)
	m.now = time.Now()
	u := logTestUser("Raider")
	memberReqCleanup(t, []int64{m.chat.Id}, []int64{u.Id})
	lockdownCleanup(t, m.chat.Id)
	m.say(u, nil)
	m.wantStored(m.chat.Id, 1, 1)

	const until = 1_900_000_000
	if _, _, err := lockdown.RecordJoin(lockdown.JoinRecord{
		LockdownID: 1, ChatID: m.chat.Id, UserID: u.Id, State: "banned", BanUntil: until,
	}); err != nil {
		t.Fatal(err)
	}
	upd := &gotgbot.ChatMemberUpdated{
		Chat: m.chat, From: gotgbot.User{Id: m.bot.Id, IsBot: true},
		OldChatMember: gotgbot.ChatMemberMember{User: u},
		NewChatMember: gotgbot.ChatMemberBanned{User: u, UntilDate: until},
	}
	c := ext.NewContext(m.bot, &gotgbot.Update{ChatMember: upd}, nil)
	if err := lockdownModule.lockdownOnKicked(m.bot, c); err != ext.EndGroups {
		t.Fatalf("lockdownOnKicked = %v", err)
	}
	m.wantStored(m.chat.Id, 0, 0)

	// A message sent before the ban and handled after it is not kept either.
	m.say(u, func(msg *gotgbot.Message) { msg.MessageId, msg.Date = 901, time.Now().Unix()-30 })
	m.wantStored(m.chat.Id, 0, 0)
}
