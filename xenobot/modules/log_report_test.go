//go:build testtools

package modules

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

func TestReportLogPost(t *testing.T) {
	e := newReportEnv(t)
	channel := uniqueModuleChatID()
	if err := logchannels.Set(e.chat.Id, e.chat.Title, channel); err != nil {
		t.Fatalf("logchannels.Set: %v", err)
	}
	t.Cleanup(func() { db.DB.Where("chat_id = ?", e.chat.Id).Delete(&models.LogChannel{}) })
	mreqSwap(t, &logNow, func() time.Time { return time.Date(2026, 12, 21, 12, 0, 30, 0, time.UTC) })

	reporter := e.users[0]
	reporter.Username = "uma_reporter"
	ctx := newReportReplyContext(e.bot, e.chat, reporter, e.member, "/report <spam> here")
	ctx.EffectiveMessage.ReplyToMessage.MessageId = 505
	if err := reportsModule.report(e.bot, ctx); err != ext.EndGroups {
		t.Fatalf("report error = %v", err)
	}
	raidPosts.wait()

	var posts []string
	for _, c := range e.raw.callsFor("sendMessage") {
		if fmt.Sprint(c.Params["chat_id"]) == strconv.FormatInt(channel, 10) {
			posts = append(posts, fmt.Sprint(c.Params["text"]))
		}
	}
	link := showsUpJumpURL(e.chat.Id, 505)
	want := []string{
		"🆘 #REPORT",
		fmt.Sprintf(`<b>• Who:</b> <a href="https://t.me/uma_reporter">Uma</a> [<code>%d</code>]`, reporter.Id),
		fmt.Sprintf(`<b>• Whom:</b> <a href="tg://user?id=%d">Mal&lt;b&gt;</a> [<code>%d</code>]`, e.member.Id, e.member.Id),
		"<b>• Reason:</b> &lt;spam&gt; here",
		`<b>• </b><a href="` + link + `">👀 View message</a>`,
		fmt.Sprintf("#id%d #id%d", e.member.Id, reporter.Id),
	}
	if len(posts) != 1 || link == "" || !logPostHas(posts[0], want...) {
		t.Fatalf("posts = %q, want %q", posts, want)
	}

	// The words of a message that mentions the admins are not a reason.
	mention := newReportReplyContext(e.bot, e.chat, e.users[1], gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Other"}, "@admin look")
	mention.EffectiveMessage.ReplyToMessage.MessageId = 506
	_ = reportsModule.report(e.bot, mention)
	raidPosts.wait()
	posts = posts[:0]
	for _, c := range e.raw.callsFor("sendMessage") {
		if fmt.Sprint(c.Params["chat_id"]) == strconv.FormatInt(channel, 10) {
			posts = append(posts, fmt.Sprint(c.Params["text"]))
		}
	}
	if len(posts) != 2 || strings.Contains(posts[1], "Reason") {
		t.Fatalf("posts = %q, want the second without a reason", posts)
	}
}
