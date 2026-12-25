//go:build testtools

package modules

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
)

// sent delivers a message of u with id and returns it; edit then delivers its edit.
func (m *memberLog) sent(u gotgbot.User, id int64, set func(*gotgbot.Message)) *gotgbot.Message {
	m.t.Helper()
	var msg *gotgbot.Message
	m.say(u, func(x *gotgbot.Message) {
		x.MessageId = id
		if set != nil {
			set(x)
		}
		msg = x
	})
	return msg
}

func (m *memberLog) edit(msg *gotgbot.Message, set func(*gotgbot.Message)) []string {
	m.t.Helper()
	m.now = m.now.Add(time.Minute)
	edited := *msg
	edited.EditDate = m.now.Unix()
	if set != nil {
		set(&edited)
	}
	m.deliver(&gotgbot.Update{EditedMessage: &edited})
	*msg = edited
	return m.take()
}

func TestLogEditedMessages(t *testing.T) {
	m := newMemberLog(t)
	m.categories(false, true)
	u := logTestUser("Writer")

	msg := m.sent(u, 100, func(x *gotgbot.Message) { x.Text = "one <two>\nthree" })
	if posts := m.take(); len(posts) != 0 {
		t.Fatalf("a new message posted %q", posts)
	}
	logWant(t, m.edit(msg, func(x *gotgbot.Message) { x.Text = "four" }),
		"✏️ #РЕДАГОВАНО", "<b>• Хто:</b> "+logWho(u), "<b>• Було:</b> <code>one &lt;two&gt;\nthree</code>",
		"<b>• Стало:</b> <code>four</code>", showsUpJumpURL(m.chat.Id, 100), fmt.Sprintf("#id%d", u.Id))

	preview := func(x *gotgbot.Message) {
		x.LinkPreviewOptions = &gotgbot.LinkPreviewOptions{Url: "https://example.com"}
	}
	if posts := m.edit(msg, preview); len(posts) != 0 {
		t.Fatalf("an edit that only added a link preview posted %q", posts)
	}

	photo := m.sent(u, 101, func(x *gotgbot.Message) { x.Text, x.Caption, x.Photo = "", "cap", []gotgbot.PhotoSize{{}} })
	logWant(t, m.edit(photo, func(x *gotgbot.Message) { x.Photo, x.Video = nil, &gotgbot.Video{} }),
		"<code>[photo] cap</code>", "<code>[video] cap</code>")
	logWant(t, m.edit(photo, func(x *gotgbot.Message) { x.Caption = "" }), "<code>[video]</code>")

	// A message the log never saw: the old text is not known.
	unseen := &gotgbot.Message{MessageId: 102, Date: m.now.Unix(), Chat: m.chat, From: &u, Text: "new words"}
	logWant(t, m.edit(unseen, nil), "<b>• Було:</b> невідомо", "<code>new words</code>")
	// And an edit with no words, such as a live location, says nothing.
	moving := &gotgbot.Message{MessageId: 103, Date: m.now.Unix(), Chat: m.chat, From: &u, Location: &gotgbot.Location{}}
	if posts := m.edit(moving, nil); len(posts) != 0 {
		t.Fatalf("a live location posted %q", posts)
	}

	// Telegram cannot delete such old messages and the text is gone from here; nothing is posted.
	old := &gotgbot.Message{MessageId: 104, Date: m.now.Add(-48 * time.Hour).Unix(), Chat: m.chat, From: &u, Text: "x"}
	if posts := m.edit(old, nil); len(posts) != 0 {
		t.Fatalf("an old edit posted %q", posts)
	}

	// A command the bot handles is not kept and its edit is not posted.
	LoadChat(m.dispatcher)
	command := func(x *gotgbot.Message) {
		x.Text, x.Entities = "/forgetme", []gotgbot.MessageEntity{{Type: "bot_command", Length: 9}}
	}
	cmd := m.sent(logTestUser("Cmd"), 105, command)
	if posts := m.edit(cmd, func(x *gotgbot.Message) { x.Text = "/forgetme now" }); len(posts) != 0 {
		t.Fatalf("a command's edit posted %q", posts)
	}

	// Words edited into a command are shown all the same.
	hidden := m.sent(u, 108, func(x *gotgbot.Message) { x.Text = "abuse" })
	logWant(t, m.edit(hidden, command), "<b>• Було:</b> <code>abuse</code>", "<code>/forgetme</code>")

	// An old edit that arrives late changes nothing.
	late := m.sent(u, 106, func(x *gotgbot.Message) { x.Text = "a" })
	first := *late
	logWant(t, m.edit(late, func(x *gotgbot.Message) { x.Text = "b" }), "<code>b</code>")
	first.EditDate, first.Text = first.Date+1, "stale"
	m.deliver(&gotgbot.Update{EditedMessage: &first})
	if posts := m.take(); len(posts) != 0 {
		t.Fatalf("a late edit posted %q", posts)
	}

	// A forgotten member's old text is not shown.
	gone := m.sent(u, 107, func(x *gotgbot.Message) { x.Text = "secret" })
	m.take()
	chatMarkForgotten(context.Background(), m.chat.Id, u.Id, m.now.Unix()+60)
	post := logWant(t, m.edit(gone, func(x *gotgbot.Message) { x.Text = "after" }), "<b>• Було:</b> невідомо")
	if strings.Contains(post, "secret") {
		t.Fatalf("a forgotten text was shown:\n%s", post)
	}
}

func TestLogEditedMessagesFit(t *testing.T) {
	m := newMemberLog(t)
	m.categories(false, true)
	u := logTestUser("Long")
	msg := m.sent(u, 200, func(x *gotgbot.Message) { x.Text = strings.Repeat("😀", 2000) })
	post := logWant(t, m.edit(msg, func(x *gotgbot.Message) { x.Text = strings.Repeat("🦊", 2000) }),
		"Було", "Стало", "…</code>", showsUpJumpURL(m.chat.Id, 200))
	if units := utf16Units(logHTMLTag.ReplaceAllString(post, "")); units > modLogMaxUnits {
		t.Fatalf("visible units = %d", units)
	}
}

func TestLogKeepsTexts(t *testing.T) {
	m := newMemberLog(t)
	ctx := context.Background()
	if logKeepsTexts(ctx, m.chat.Id) {
		t.Fatal("texts are kept by default")
	}
	m.categories(false, true)
	if !logKeepsTexts(ctx, m.chat.Id) {
		t.Fatal("texts are not kept while the category is on")
	}
	if err := logchannels.Unset(m.chat.Id); err != nil {
		t.Fatal(err)
	}
	if logKeepsTexts(ctx, m.chat.Id) || logKeepsTexts(ctx, uniqueModuleChatID()) {
		t.Fatal("texts are kept without a log channel")
	}
}

// A text is stored for at least 24 and at most 48 hours after it was sent.
func TestLogTextsAreDroppedAfterTwoDays(t *testing.T) {
	m := newMemberLog(t)
	m.categories(false, true)
	u := logTestUser("Steady")
	stored := func() []string {
		t.Helper()
		out, err := modLogRedis().ZRange(context.Background(), logTextKey(m.chat.Id, u.Id), 0, -1).Result()
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	// Writing renews the key's expiry, so only the script can drop what has aged.
	var first *gotgbot.Message
	for i, text := range []string{"first", "second", "third"} {
		msg := m.sent(u, int64(300+i), func(x *gotgbot.Message) { x.Text = text })
		if i == 0 {
			first = msg
		}
		m.now = m.now.Add(11 * time.Hour)
	}
	if got := stored(); len(got) != 3 {
		t.Fatalf("stored = %q, want three texts under 24 h old", got)
	}
	if ttl := m.mr.TTL(logTextKey(m.chat.Id, u.Id)); ttl != 24*time.Hour {
		t.Fatalf("the texts expire %v after the last write, want 24 h", ttl)
	}
	m.now = m.now.Add(3 * time.Hour)
	m.sent(u, 303, func(x *gotgbot.Message) { x.Text = "fourth" })
	got := strings.Join(stored(), "\n")
	if len(stored()) != 2 || !strings.Contains(got, "third") || !strings.Contains(got, "fourth") {
		t.Fatalf("stored = %q, want the last two", got)
	}
	// An edit of an aged message is not stored again, or it would be kept past 48 h.
	logWant(t, m.edit(first, func(x *gotgbot.Message) { x.Text = "edited late" }), "<code>edited late</code>")
	if got := strings.Join(stored(), "\n"); strings.Contains(got, "edited late") {
		t.Fatalf("stored = %q", got)
	}
}
