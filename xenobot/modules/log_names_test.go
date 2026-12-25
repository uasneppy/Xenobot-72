//go:build testtools

package modules

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"
	logrustest "github.com/sirupsen/logrus/hooks/test"

	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
)

// say delivers a message of u. Each call gets its own minute, so no post is summarised.
func (m *memberLog) say(u gotgbot.User, edit func(*gotgbot.Message)) {
	m.t.Helper()
	m.now = m.now.Add(time.Minute)
	msg := &gotgbot.Message{MessageId: 900, Date: m.now.Unix(), Chat: m.chat, From: &u, Text: "hello"}
	if edit != nil {
		edit(msg)
	}
	m.deliver(&gotgbot.Update{Message: msg})
}

// keys are the log's own Redis keys.
func (m *memberLog) keys() []string {
	var out []string
	for _, k := range m.mr.Keys() {
		if strings.HasPrefix(k, "xenobot:log:name:") || strings.HasPrefix(k, "xenobot:log:text:") {
			out = append(out, k)
		}
	}
	return out
}

func (m *memberLog) categories(names, messages bool) {
	m.t.Helper()
	for category, on := range map[string]bool{logchannels.CategoryNames: names, logchannels.CategoryMessages: messages} {
		if err := logchannels.SetCategory(m.chat.Id, category, on); err != nil {
			m.t.Fatal(err)
		}
	}
	// Turning one off deletes in the background; a message stored before that ends would go with it.
	raidPosts.wait()
}

func TestLogNames(t *testing.T) {
	m := newMemberLog(t)
	m.categories(true, false)
	u := logTestUser("Nova")
	u.LastName, u.Username = "Star", "nova_person"

	m.say(u, nil)
	m.say(u, nil)
	if posts := m.take(); len(posts) != 0 {
		t.Fatalf("a first sight and an unchanged name posted %q", posts)
	}

	renamed := u
	renamed.FirstName = "Ada <b>"
	m.say(renamed, nil)
	post := logWant(t, m.take(), "✏️ #ІМЯ", "<b>• Було:</b> Nova Star", "<b>• Стало:</b> Ada &lt;b&gt; Star",
		"https://t.me/nova_person", fmt.Sprintf("#id%d", u.Id))
	if strings.Contains(post, "Юзернейм") {
		t.Fatalf("an unchanged username posted:\n%s", post)
	}

	// A late update of the old name must not post the change backwards, with or without the
	// in-process memory.
	logNameSeen.Purge()
	m.say(u, func(msg *gotgbot.Message) { msg.Date = 5 })
	if posts := m.take(); len(posts) != 0 {
		t.Fatalf("an older message posted %q", posts)
	}

	// Another replica that sees the same change posts nothing.
	logNameSeen.Purge()
	m.say(renamed, nil)
	if posts := m.take(); len(posts) != 0 {
		t.Fatalf("a second replica posted %q", posts)
	}

	both := renamed
	both.FirstName, both.Username = "Ada", ""
	m.say(both, nil)
	posts := m.take()
	if len(posts) != 2 {
		t.Fatalf("name and username changed: posts = %q", posts)
	}
	all := strings.Join(posts, "\n")
	for _, want := range []string{"#ІМЯ", "✏️ #ЮЗЕРНЕЙМ", "<b>• Було:</b> @nova_person", "<b>• Стало:</b> немає"} {
		if !strings.Contains(all, want) {
			t.Fatalf("posts lack %q: %q", want, posts)
		}
	}
}

func TestLogNamesSeedOnJoin(t *testing.T) {
	m := newMemberLog(t)
	m.categories(true, false)
	u := logTestUser("Joiner")
	if err := logchannels.SetCategory(m.chat.Id, logchannels.CategoryUser, false); err != nil {
		t.Fatal(err)
	}
	m.now = m.now.Add(time.Minute)
	m.change(u, gotgbot.ChatMemberLeft{User: u}, gotgbot.ChatMemberMember{User: u}, func(c *gotgbot.ChatMemberUpdated) {
		c.Date = m.now.Unix()
	})
	if posts := m.take(); len(posts) != 0 {
		t.Fatalf("a join posted %q", posts)
	}
	u.FirstName = "Renamed"
	m.say(u, nil)
	logWant(t, m.take(), "#ІМЯ", "<b>• Було:</b> Joiner", "<b>• Стало:</b> Renamed")
}

func TestLogNamesAndTextsOffCostNothing(t *testing.T) {
	m := newMemberLog(t)
	m.categories(false, false)
	u := logTestUser("Quiet")
	m.say(u, nil)
	u.FirstName = "Other"
	m.say(u, nil)
	m.deliver(&gotgbot.Update{EditedMessage: &gotgbot.Message{
		MessageId: 900, Date: m.now.Unix(), EditDate: m.now.Unix(), Chat: m.chat, From: &u, Text: "changed",
	}})
	if posts := m.take(); len(posts) != 0 || len(m.keys()) != 0 {
		t.Fatalf("posts = %q, keys = %v", posts, m.keys())
	}
}

func TestLogNamesAndTextsSkipNonMembers(t *testing.T) {
	m := newMemberLog(t)
	m.categories(true, true)
	bot := gotgbot.User{Id: uniqueLinkOwnerID(), IsBot: true, FirstName: "Helper"}
	m.say(bot, nil)
	m.say(logTestUser("Admin"), func(msg *gotgbot.Message) {
		msg.SenderChat = &gotgbot.Chat{Id: m.chat.Id, Type: "supergroup"}
	})
	m.say(logTestUser("Chan"), func(msg *gotgbot.Message) {
		msg.SenderChat = &gotgbot.Chat{Id: -1001234500003, Type: "channel"}
	})
	m.say(logTestUser("Gone"), func(msg *gotgbot.Message) {
		msg.Text, msg.LeftChatMember = "", &gotgbot.User{Id: 1}
	})
	if keys := m.keys(); len(keys) != 0 {
		t.Fatalf("keys = %v", keys)
	}
}

func TestLogForgetNamesAndTexts(t *testing.T) {
	m := newMemberLog(t)
	m.categories(true, true)
	LoadChat(m.dispatcher)
	u := logTestUser("Leaver")
	other := logTestUser("Stays")
	memberReqCleanup(t, []int64{m.chat.Id}, []int64{u.Id, other.Id})
	m.say(u, nil)
	m.say(other, nil)
	if got := len(m.keys()); got != 4 {
		t.Fatalf("keys = %v", m.keys())
	}

	m.say(u, func(msg *gotgbot.Message) {
		msg.Text, msg.Entities = "/forgetme", []gotgbot.MessageEntity{{Type: "bot_command", Length: 9}}
	})
	if got := m.keys(); len(got) != 2 {
		t.Fatalf("after /forgetme keys = %v", got)
	}
	// Seeded again in silence: nothing of the old name is left to compare with.
	logNameSeen.Purge()
	u.FirstName = "New"
	m.say(u, nil)
	if posts := m.take(); len(posts) != 0 {
		t.Fatalf("posts = %q", posts)
	}

	chatForgetMember(context.Background(), m.chat.Id, u.Id)
	chatForgetMember(context.Background(), m.chat.Id, other.Id)
	if got := m.keys(); len(got) != 0 {
		t.Fatalf("after a leave keys = %v", got)
	}
}

func TestLogNamesAndTextsKeepRecordsOutOfTheLog(t *testing.T) {
	m := newMemberLog(t)
	m.categories(true, true)
	u := logTestUser("SentinelName")
	hook := logrustest.NewGlobal()
	level := log.GetLevel()
	log.SetLevel(log.DebugLevel)
	t.Cleanup(func() { log.SetLevel(level) })
	m.mr.SetError("broken")
	defer m.mr.SetError("")
	m.say(u, func(msg *gotgbot.Message) { msg.Text = "SentinelText" })
	for _, e := range hook.AllEntries() {
		line, _ := e.String()
		if strings.Contains(line, "Sentinel") {
			t.Fatalf("a log line holds member data: %s", line)
		}
	}
}
