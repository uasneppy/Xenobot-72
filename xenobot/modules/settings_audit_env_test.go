//go:build testtools

package modules

import (
	"fmt"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

// auditEnv is the settings environment with the real locales, the group in English and linked to a
// log channel, and a private menu of its owner.
type auditEnv struct {
	*settingsEnv
	owner   gotgbot.User
	channel int64
	msgID   int64
}

func newAuditEnv(t *testing.T) *auditEnv {
	t.Helper()
	e := &auditEnv{settingsEnv: newSettingsEnvWith(t, settingsEnvOptions{RealLocale: true}), channel: uniqueModuleChatID()}
	e.owner = e.newOwner(e.chat)
	e.fake.setBotRole(e.chat.Id, staffRoleAdmin)
	if err := lang.ChangeGroupLanguage(e.chat.Id, "en"); err != nil {
		t.Fatal(err)
	}
	if err := logchannels.Set(e.chat.Id, e.chat.Title, e.channel); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB.Where("chat_id = ?", e.chat.Id).Delete(&models.LogChannel{}) })
	e.msgID = e.updateID()
	return e
}

// posts are the texts sent to the log channel, after the posting goroutines are done.
func (e *auditEnv) posts() []string {
	var out []string
	for _, sent := range e.fake.sentTo(e.channel) {
		out = append(out, fmt.Sprint(sent.Params["text"]))
	}
	return out
}

// press is a button of the owner's private menu for the environment's group.
func (e *auditEnv) press(kv ...string) {
	e.t.Helper()
	e.pressPrivate(e.owner, e.msgID, e.privateFields(e.chat.Id, kv...))
}

// onePost runs act and returns the one post it made, failing on none or more than one.
func (e *auditEnv) onePost(t *testing.T, act func()) string {
	t.Helper()
	before := len(e.posts())
	act()
	posts := e.posts()[before:]
	if len(posts) != 1 {
		t.Fatalf("posts = %d, want 1: %q\nlast answer: %v", len(posts), posts, e.lastAnswer())
	}
	return posts[0]
}

func (e *auditEnv) noPost(t *testing.T, act func()) {
	t.Helper()
	before := len(e.posts())
	act()
	if posts := e.posts()[before:]; len(posts) != 0 {
		t.Fatalf("posts = %q, want none", posts)
	}
}

func (e *auditEnv) lastAnswer() any {
	calls := e.fake.callsFor("answerCallbackQuery")
	if len(calls) == 0 {
		return nil
	}
	return calls[len(calls)-1].Params["text"]
}

// auditPress is one change of a page: what is pressed and the lines its post holds. again presses it
// once more, which changes nothing and posts nothing.
type auditPress struct {
	name  string
	press []string
	want  []string
	again bool
}

func (e *auditEnv) run(t *testing.T, section string, cases []auditPress) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e.t = t
			post := e.onePost(t, func() { e.press(c.press...) })
			for _, want := range append([]string{"⚙️ #", section + "\n"}, c.want...) {
				if !strings.Contains(post, want) {
					t.Errorf("post lacks %q:\n%s", want, post)
				}
			}
			if c.again {
				e.noPost(t, func() { e.press(c.press...) })
			}
		})
	}
}

func auditLine(name, was, now string) string {
	return "<b>• " + name + ":</b> " + was + " → " + now + "\n"
}

// otherThanSettingsPosts leaves out the settings log's own posts, for a test that counts what else
// reaches a log channel.
func otherThanSettingsPosts(sent []staffSentMessage) []staffSentMessage {
	var rest []staffSentMessage
	for _, message := range sent {
		if !strings.HasPrefix(fmt.Sprint(message.Params["text"]), "⚙️ #") {
			rest = append(rest, message)
		}
	}
	return rest
}
