//go:build testtools

package modules

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/approvals"
	"github.com/uasneppy/Xenobot-72/xenobot/db/captcha"
	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/warns"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

type adminLogSite struct {
	t       *testing.T
	client  *moduleBotClient
	bot     *gotgbot.Bot
	chat    gotgbot.Chat
	channel int64
}

// adminLogAdmin is the Telegram service account, an administrator everywhere.
var adminLogAdmin = gotgbot.User{Id: 777000, FirstName: "Telegram"}

var adminLogTarget = gotgbot.User{Id: 42, FirstName: "Member"}

func newAdminLogSite(t *testing.T) *adminLogSite {
	t.Helper()
	withRealLocales(t)
	s := &adminLogSite{
		t: t, client: newModuleBotClient(), channel: uniqueModuleChatID(),
		chat: gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Admin <Log>"},
	}
	s.bot = newModuleTestBot(s.client)
	if err := logchannels.Set(s.chat.Id, s.chat.Title, s.channel); err != nil {
		t.Fatalf("logchannels.Set: %v", err)
	}
	t.Cleanup(func() { db.DB.Where("chat_id = ?", s.chat.Id).Delete(&models.LogChannel{}) })
	mreqSwap(t, &logNow, func() time.Time { return time.Date(2026, 12, 21, 12, 0, 30, 0, time.UTC) })
	return s
}

func logPostsTo(client *moduleBotClient, channel int64) []string {
	var posts []string
	for _, c := range client.callsFor("sendMessage") {
		if fmt.Sprint(c.Params["chat_id"]) == strconv.FormatInt(channel, 10) {
			posts = append(posts, fmt.Sprint(c.Params["text"]))
		}
	}
	return posts
}

func (s *adminLogSite) posts() []string { return logPostsTo(s.client, s.channel) }

func (s *adminLogSite) msg(text string) *ext.Context {
	return newModuleMessageContext(s.bot, s.chat, adminLogAdmin, text)
}

func (s *adminLogSite) reply(text string) *ext.Context {
	return newBanReplyContext(s.bot, s.chat, adminLogAdmin, adminLogTarget, text)
}

func (s *adminLogSite) press(data string) *ext.Context {
	return newModuleCallbackContext(s.bot, s.chat, adminLogAdmin, data)
}

func (s *adminLogSite) command(ctx *ext.Context) *helpers.CommandContext {
	s.t.Helper()
	c, err := helpers.BuildCommandContext(s.bot, ctx)
	if err != nil {
		s.t.Fatalf("BuildCommandContext: %v", err)
	}
	return c
}

// one fails unless exactly one post was made since the last call, holding the lines in this order.
func (s *adminLogSite) one(what string, seen *int, lines ...string) string {
	s.t.Helper()
	posts := s.posts()
	if len(posts) != *seen+1 {
		s.t.Fatalf("%s: %d new posts, want 1: %q", what, len(posts)-*seen, posts[*seen:])
	}
	*seen = len(posts)
	post := posts[len(posts)-1]
	if !logPostHas(post, lines...) {
		s.t.Fatalf("%s: post = %q, want %q", what, post, lines)
	}
	return post
}

func (s *adminLogSite) none(what string, seen int) {
	s.t.Helper()
	if posts := s.posts(); len(posts) != seen {
		s.t.Fatalf("%s: posted %q, want nothing", what, posts[seen:])
	}
}

const (
	logWhoTelegram  = `<b>• Хто:</b> <a href="tg://user?id=777000">Telegram</a> [<code>777000</code>]`
	logWhomMember   = `<b>• Кому:</b> <a href="tg://user?id=42">Member</a> [<code>42</code>]`
	logAuthorMember = `<b>• Автор:</b> <a href="tg://user?id=42">Member</a> [<code>42</code>]`
	logWhoAnon      = `<b>• Хто:</b> адмін`
)

func TestLogApprovals(t *testing.T) {
	s := newAdminLogSite(t)
	seen := 0

	_ = approvalsModule.approveUser(s.bot, s.reply("/approve trusted <b>"))
	post := s.one("/approve", &seen, "✅ #СХВАЛЕНО", logWhoTelegram, "<b>• Причина:</b> trusted &lt;b&gt;", "#id42 #id777000")
	if !strings.Contains(post, "<b>• Кому:</b> ") {
		t.Errorf("post = %q, want whom", post)
	}
	_ = approvalsModule.approveUser(s.bot, s.reply("/approve again"))
	s.none("/approve of an approved member", seen)

	_ = approvalsModule.unapproveUser(s.bot, s.reply("/unapprove"))
	s.one("/unapprove", &seen, "❎ #СХВАЛЕННЯ_ЗНЯТО", logWhoTelegram, "#id42 #id777000")
	_ = approvalsModule.unapproveUser(s.bot, s.reply("/unapprove"))
	s.none("/unapprove of nobody", seen)

	_ = approvalsModule.unapproveAllCallback(s.bot, s.press(encodeCallbackData("rmAllApprovals", map[string]string{"a": "yes"})))
	s.none("/unapproveall with nobody approved", seen)
	for _, id := range []int64{43, 44} {
		if err := approvals.AddApprovedUser(s.chat.Id, id, adminLogAdmin.Id, ""); err != nil {
			t.Fatal(err)
		}
	}
	_ = approvalsModule.unapproveAllCallback(s.bot, s.press(encodeCallbackData("rmAllApprovals", map[string]string{"a": "no"})))
	s.none("/unapproveall cancelled", seen)
	_ = approvalsModule.unapproveAllCallback(s.bot, s.press(encodeCallbackData("rmAllApprovals", map[string]string{"a": "yes"})))
	s.one("/unapproveall", &seen, "❎ #СХВАЛЕННЯ_ЗНЯТО", logWhoTelegram, "<b>• Кількість:</b> 2",
		"<b>• Команда:</b> <code>/unapproveall</code>", "#id777000")

	anon := s.reply("/approve")
	markAnonymousActor(anon)
	_ = approvalsModule.approveUser(s.bot, anon)
	if post := s.one("an anonymous /approve", &seen, "✅ #СХВАЛЕНО", logWhoAnon, "#id42"); strings.Contains(post, "777000") {
		t.Errorf("post names the anonymous admin: %q", post)
	}
}

func TestLogAdminRights(t *testing.T) {
	s := newAdminLogSite(t)
	seen := 0
	v := logTestView(t, "uk")
	right := func(key string) string { return logWord(v.Tr, key, nil) }

	_ = adminModule.promote(s.command(s.reply("/promote Captain<>")))
	post := s.one("/promote", &seen, "⭐ #ПІДВИЩЕННЯ", logWhoTelegram, logWhomMember,
		"<b>• Посада:</b> Captain&lt;&gt;", "#id42 #id777000")
	if !strings.Contains(post, "<b>• Надано:</b> ") || !strings.Contains(post, right("log_w_right_delete_messages")) {
		t.Errorf("post = %q, want the rights given", post)
	}

	s.client.errors["setChatAdministratorCustomTitle"] = errors.New("no")
	_ = adminModule.promote(s.command(s.reply("/promote Captain")))
	if post := s.one("/promote whose title failed", &seen, "⭐ #ПІДВИЩЕННЯ"); strings.Contains(post, "Посада") {
		t.Errorf("post names a title that was not set: %q", post)
	}
	delete(s.client.errors, "setChatAdministratorCustomTitle")

	s.client.errors["promoteChatMember"] = errors.New("no")
	_ = adminModule.promote(s.command(s.reply("/promote")))
	s.none("a refused /promote", seen)
	delete(s.client.errors, "promoteChatMember")

	// A bot with no right to give leaves the member as they were.
	s.client.responses["getChatMember"] = []byte(`{"status":"member","user":{"id":42,"is_bot":false,"first_name":"Member"}}`)
	bot := s.bot.Id
	s.bot.Id = 4242
	_ = adminModule.promote(s.command(s.reply("/promote")))
	s.bot.Id = bot
	s.none("a /promote that gave nothing", seen)

	s.client.responses["getChatMember"] = []byte(
		`{"status":"administrator","user":{"id":42,"is_bot":false,"first_name":"Member"},"custom_title":"New <t>"}`)
	s.client.responses["getChatAdministrators"] = []byte(`[{"status":"administrator","user":{"id":999,"is_bot":true,"first_name":"Xenobot-72"}},` +
		`{"status":"administrator","user":{"id":42,"is_bot":false,"first_name":"Member"}}]`)
	cache.InvalidateAdminCache(s.chat.Id)

	_ = adminModule.setTitle(s.command(s.reply("/title New <t>")))
	s.one("/title", &seen, "🏅 #ПОСАДА", logWhoTelegram, "<b>• Стало:</b> New &lt;t&gt;", "#id42 #id777000")

	s.client.errors["setChatAdministratorCustomTitle"] = errors.New("no")
	_ = adminModule.setTitle(s.command(s.reply("/title Other")))
	s.none("a refused /title", seen)

	_ = adminModule.demote(s.command(s.reply("/demote")))
	s.one("/demote", &seen, "🔻 #ПОНИЖЕННЯ", logWhoTelegram, "#id42 #id777000")

	s.client.errors["promoteChatMember"] = errors.New("no")
	_ = adminModule.demote(s.command(s.reply("/demote")))
	s.none("a refused /demote", seen)
}

func TestLogGroupProfile(t *testing.T) {
	s := newAdminLogSite(t)
	seen := 0

	_ = adminModule.setGTitle(s.command(s.msg("/setgtitle New <one>")))
	s.one("/setgtitle", &seen, "🏷️ #НАЗВА", logWhoTelegram, "<b>• Було:</b> Admin &lt;Log&gt;",
		"<b>• Стало:</b> New &lt;one&gt;", "#id777000")
	_ = adminModule.setGTitle(s.command(s.msg("/setgtitle Admin <Log>")))
	s.none("/setgtitle with the same title", seen)

	_ = adminModule.setGDesc(s.command(s.msg("/setgdesc rules here")))
	s.one("/setgdesc", &seen, "📝 #ОПИС_ГРУПИ", "Змінено", logWhoTelegram, "#id777000")
	s.client.errors["setChatDescription"] = errors.New("not modified")
	_ = adminModule.setGDesc(s.command(s.msg("/setgdesc rules here")))
	s.none("a refused /setgdesc", seen)

	picture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("jpeg"))
	}))
	t.Cleanup(picture.Close)
	mreqSwap(t, &backupDownloadBaseURL, picture.URL+"/bot")
	s.client.responses["getFile"] = []byte(`{"file_id":"p","file_unique_id":"u","file_path":"photos/p.jpg"}`)
	newPhoto := s.msg("/setgpic")
	newPhoto.EffectiveMessage.ReplyToMessage = &gotgbot.Message{MessageId: 9, Chat: s.chat, Photo: []gotgbot.PhotoSize{{FileId: "p"}}}
	_ = adminModule.setGPic(s.command(newPhoto))
	s.one("/setgpic", &seen, "🖼 #ФОТО_ГРУПИ", "Нове фото групи", logWhoTelegram, "#id777000")

	s.client.errors["getFile"] = errors.New("no")
	photo := s.msg("/setgpic")
	photo.EffectiveMessage.ReplyToMessage = &gotgbot.Message{MessageId: 9, Chat: s.chat, Photo: []gotgbot.PhotoSize{{FileId: "p"}}}
	_ = adminModule.setGPic(s.command(photo))
	s.none("a /setgpic that failed", seen)
	_ = adminModule.setGTitle(s.command(s.msg("/setgtitle")))
	s.none("/setgtitle without a title", seen)
}

func TestLogPurges(t *testing.T) {
	s := newAdminLogSite(t)
	seen := 0

	purge := newPurgeReplyContext(s.bot, s.chat, adminLogAdmin, "/purge spam <wave>", 120, 118)
	_ = purgesModule.purge(s.bot, purge)
	s.one("/purge", &seen, "🧹 #ОЧИЩЕННЯ", logWhoTelegram, "<b>• Видалено:</b> 2 / 2",
		"<b>• Причина:</b> spam &lt;wave&gt;", "#id777000")

	_ = purgesModule.purgeFrom(s.bot, newPurgeReplyContext(s.bot, s.chat, adminLogAdmin, "/purgefrom", 140, 130))
	s.none("/purgefrom", seen)
	_ = purgesModule.purgeTo(s.bot, newPurgeReplyContext(s.bot, s.chat, adminLogAdmin, "/purgeto", 141, 132))
	s.one("/purgeto", &seen, "🧹 #ОЧИЩЕННЯ", logWhoTelegram, "<b>• Видалено:</b> 3 / 3", "#id777000")

	s.client.errors["deleteMessage"] = &gotgbot.TelegramError{Code: 400, Description: "Bad Request: message can't be deleted"}
	_ = purgesModule.purge(s.bot, newPurgeReplyContext(s.bot, s.chat, adminLogAdmin, "/purge", 150, 149))
	s.none("a /purge that deleted nothing", seen)
	_ = purgesModule.delCmd(s.bot, newPurgeReplyContext(s.bot, s.chat, adminLogAdmin, "/del", 160, 159))
	s.none("a /del that deleted nothing", seen)
	delete(s.client.errors, "deleteMessage")

	_ = purgesModule.delCmd(s.bot, newPurgeReplyContext(s.bot, s.chat, adminLogAdmin, "/del", 161, 159))
	s.one("/del", &seen, "🗑 #DELETE", logWhoTelegram, logWhomMember, "#id42 #id777000")

	anon := newPurgeReplyContext(s.bot, s.chat, adminLogAdmin, "/del", 163, 162)
	anon.EffectiveMessage.ReplyToMessage.From = &gotgbot.User{Id: lockdownGroupAnonymousBot, IsBot: true}
	anon.EffectiveMessage.ReplyToMessage.SenderChat = &gotgbot.Chat{Id: s.chat.Id, Type: "supergroup", Title: s.chat.Title}
	_ = purgesModule.delCmd(s.bot, anon)
	s.one("/del of an anonymous admin's message", &seen, "🗑 #DELETE", logWhoTelegram, "<b>• Кому:</b> адмін", "#id777000")

	s.client.responses["getChatMember"] = []byte(
		`{"status":"administrator","user":{"id":777000,"first_name":"Telegram"},"can_delete_messages":true}`)
	_ = purgesModule.deleteButtonHandler(s.bot, s.press(encodeCallbackData("deleteMsg", map[string]string{"m": "170"})))
	s.one("the delete button", &seen, "🗑 #DELETE", logWhoTelegram, "#id777000")
}

func TestLogPins(t *testing.T) {
	s := newAdminLogSite(t)
	seen := 0
	link := func(id int64) string {
		return `<b>• </b><a href="` + showsUpJumpURL(s.chat.Id, id) + `">👀 Дивитись повідомлення</a>`
	}

	pin := s.reply("/pin loud")
	replied := pin.EffectiveMessage.ReplyToMessage.MessageId
	_ = pinsModule.pin(s.command(pin))
	s.one("/pin", &seen, "📌 #ЗАКРІП", logWhoTelegram, logAuthorMember, "<b>• Текст:</b> message being moderated", "<b>• Сповіщення:</b> Увімк.", link(replied), "#id42 #id777000")
	_ = pinsModule.pin(s.command(s.reply("/pin")))
	s.one("a silent /pin", &seen, "📌 #ЗАКРІП", "<b>• Сповіщення:</b> Вимк.")

	_ = pinsModule.unpin(s.command(s.reply("/unpin")))
	s.one("/unpin of a message", &seen, "📍 #ВІДКРІПЛЕНО", logWhoTelegram, logAuthorMember, link(replied), "#id42 #id777000")
	_ = pinsModule.unpin(s.command(s.msg("/unpin")))
	s.one("/unpin", &seen, "📍 #ВІДКРІПЛЕНО", "Останнє закріплене повідомлення", logWhoTelegram, "#id777000")

	_ = pinsModule.permaPin(s.command(s.msg("/permapin hello")))
	s.one("/permapin", &seen, "📌 #ЗАКРІП", logWhoTelegram, "<b>• Команда:</b> <code>/permapin</code>", link(9001))

	yes := encodeCallbackData("unpinallbtn", map[string]string{"a": "yes"})
	_ = pinsModule.unpinallCallback(s.bot, s.press(encodeCallbackData("unpinallbtn", map[string]string{"a": "no"})))
	s.none("a cancelled /unpinall", seen)
	_ = pinsModule.unpinallCallback(s.bot, s.press(yes))
	s.one("/unpinall", &seen, "📍 #ВІДКРІПЛЕНО_ВСЕ", logWhoTelegram, "#id777000")

	for _, method := range []string{"pinChatMessage", "unpinChatMessage", "unpinAllChatMessages"} {
		s.client.errors[method] = errors.New("no")
	}
	_ = pinsModule.pin(s.command(s.reply("/pin")))
	_ = pinsModule.unpin(s.command(s.reply("/unpin")))
	_ = pinsModule.unpin(s.command(s.msg("/unpin")))
	_ = pinsModule.permaPin(s.command(s.msg("/permapin hello")))
	_ = pinsModule.unpinallCallback(s.bot, s.press(yes))
	s.none("refused pins", seen)
}

func TestLogMassActions(t *testing.T) {
	s := newAdminLogSite(t)
	seen := 0
	manualRecordsCleanup(t, s.chat.Id)
	botSiteWarnsCleanup(t, s.chat.Id)

	_ = warnsModule.warnsButtonHandler(s.bot, s.press(encodeCallbackData("rmAllChatWarns", map[string]string{"a": "yes"})))
	s.none("/resetallwarns with no warnings", seen)
	for _, id := range []int64{43, 44} {
		if _, _, err := warns.WarnUser(id, s.chat.Id, "x"); err != nil {
			t.Fatal(err)
		}
	}
	_ = warnsModule.warnsButtonHandler(s.bot, s.press(encodeCallbackData("rmAllChatWarns", map[string]string{"a": "no"})))
	s.none("a cancelled /resetallwarns", seen)
	_ = warnsModule.warnsButtonHandler(s.bot, s.press(encodeCallbackData("rmAllChatWarns", map[string]string{"a": "yes"})))
	s.one("/resetallwarns", &seen, "♻️ #RESETWARNS", logWhoTelegram, "<b>• Кількість:</b> 2",
		"<b>• Команда:</b> <code>/resetallwarns</code>", "#id777000")

	text := strings.Repeat("й", 400)
	tell := s.reply("/tell <" + text)
	_ = miscModule.echomsg(s.bot, tell)
	s.one("/tell", &seen, "🗣 #ВІД_ІМЕНІ_БОТА", logWhoTelegram, "<b>• Текст:</b> &lt;"+strings.Repeat("й", 298)+"…", "#id777000")
	_ = miscModule.echomsg(s.bot, s.reply("/tell"))
	s.none("/tell with nothing to say", seen)
	s.client.errors["sendMessage"] = errors.New("no")
	_ = miscModule.echomsg(s.bot, s.reply("/tell hi"))
	delete(s.client.errors, "sendMessage")
	// The refused send itself is the only request to the group.
	s.none("a refused /tell", seen)

	_ = captchaModule.clearPendingMessages(s.bot, s.msg("/captchaclear 42"))
	s.none("/captchaclear with nothing held", seen)
	if err := captcha.StoreMessageForCaptcha(42, s.chat.Id, 1, 1, "held", "", ""); err != nil {
		t.Fatal(err)
	}
	_ = captchaModule.clearPendingMessages(s.bot, s.msg("/captchaclear 42"))
	s.one("/captchaclear", &seen, "🧹 #КАПЧУ_ОЧИЩЕНО", logWhoTelegram, "<b>• Кількість:</b> 1", "#id42 #id777000")
}

func TestLogZombiesAndUnbanAll(t *testing.T) {
	s := newAdminLogSite(t)
	seen := 0
	withFastGroupRuns(t)

	_ = bansModule.unbanAllCallback(s.bot, s.press(encodeCallbackData("unbanall", map[string]string{"a": "yes"})))
	groupRunsRested(t)
	s.none("/unbanall of nobody", seen)
	_ = miscModule.zombies(s.bot, s.msg("/zombies"))
	groupRunsRested(t)
	s.none("/zombies with none", seen)

	seedChatUsers(t, s.chat.Id, 43, 44)
	s.client.errors["unbanChatMember"] = errors.New("no")
	_ = bansModule.unbanAllCallback(s.bot, s.press(encodeCallbackData("unbanall", map[string]string{"a": "yes"})))
	groupRunsRested(t)
	s.none("/unbanall that unbanned nobody", seen)
	delete(s.client.errors, "unbanChatMember")
	_ = bansModule.unbanAllCallback(s.bot, s.press(encodeCallbackData("unbanall", map[string]string{"a": "no"})))
	groupRunsRested(t)
	s.none("a cancelled /unbanall", seen)
	_ = bansModule.unbanAllCallback(s.bot, s.press(encodeCallbackData("unbanall", map[string]string{"a": "yes"})))
	groupRunsRested(t)
	s.one("/unbanall", &seen, "🕊 #UNBAN", logWhoTelegram, "<b>• Кількість:</b> 2",
		"<b>• Команда:</b> <code>/unbanall</code>", "#id777000")

	s.client.responses["getChatMember"] = []byte(`{"status":"member","user":{"id":43,"is_bot":false,"first_name":"Deleted Account"}}`)
	_ = miscModule.zombies(s.bot, s.msg("/zombies"))
	groupRunsRested(t)
	s.one("/zombies", &seen, "🧟 #ВИДАЛЕНІ_АКАУНТИ", logWhoTelegram, "<b>• Кількість:</b> 2", "#id777000")
}

func seedChatUsers(t *testing.T, chatID int64, users ...int64) {
	t.Helper()
	if err := chats.EnsureChatInDb(chatID, "log chat"); err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Model(&models.Chat{}).Where("chat_id = ?", chatID).Update("users", models.Int64Array(users)).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB.Where("chat_id = ?", chatID).Delete(&models.Chat{}) })
}

func TestLogReboot(t *testing.T) {
	env := newChatEnv(t)
	channel := uniqueModuleChatID()
	if err := logchannels.Set(env.chatID, "Reboot Log", channel); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB.Where("chat_id = ?", env.chatID).Delete(&models.LogChannel{}) })
	admin := rebootAdmin(env)
	posts := func() []string { return logPostsTo(env.client, channel) }

	env.deliver(rebootCommand(env, env.member("Eve"), 0))
	if got := posts(); len(got) != 0 {
		t.Fatalf("a member's /reboot posted %q", got)
	}
	env.deliver(rebootCommand(env, admin, 7))
	got := posts()
	tag := "#id" + strconv.FormatInt(admin.Id, 10)
	if len(got) != 1 || !strings.HasPrefix(got[0], "🔄 #ПЕРЕЗАПУСК_РОЗМОВИ\n") || !logPostHas(got[0], "<b>• Тема:</b> <code>7</code>", tag) {
		t.Fatalf("posts = %q", got)
	}
}

func TestLogReportClosed(t *testing.T) {
	e := newReportEnv(t)
	channel := uniqueModuleChatID()
	if err := logchannels.Set(e.chat.Id, e.chat.Title, channel); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DB.Where("chat_id = ?", e.chat.Id).Delete(&models.LogChannel{}) })
	closed := func() []string {
		var out []string
		for _, p := range logPostsTo(e.raw, channel) {
			if strings.HasPrefix(p, "☑️ #REPORT_CLOSED\n") {
				out = append(out, p)
			}
		}
		return out
	}
	e.report(t, e.users[0], 505)
	e.report(t, e.users[1], 505)
	e.act(t, e.member, reportActResolved)
	if got := closed(); len(got) != 0 {
		t.Fatalf("a member's press posted %q", got)
	}
	e.act(t, e.admin, reportActResolved)
	got := closed()
	lines := []string{
		fmt.Sprintf(`<b>• Who:</b> <a href="tg://user?id=%d">Ada</a> [<code>%d</code>]`, e.admin.Id, e.admin.Id),
		fmt.Sprintf(`<b>• Whom:</b> <a href="tg://user?id=%d">Mal&lt;b&gt;</a> [<code>%d</code>]`, e.member.Id, e.member.Id),
		"<b>• Reports:</b> 2",
		fmt.Sprintf(`<b>• First reported by:</b> <a href="tg://user?id=%d">Uma</a> [<code>%d</code>]`, e.users[0].Id, e.users[0].Id),
	}
	if len(got) != 1 || !logPostHas(got[0], lines...) {
		t.Fatalf("posts = %q, want %q", got, lines)
	}
	e.act(t, e.admin, reportActResolved)
	if got := closed(); len(got) != 1 {
		t.Fatalf("a closed card posted again: %q", got)
	}
	// The report|v1 card has the same button.
	// v1 asks the cached admin list, where the Telegram service account always is.
	e.press2(adminLogAdmin, encodeCallbackData("report", map[string]string{"a": "resolved", "u": fmt.Sprint(e.member.Id), "m": "505"}))
	got = closed()
	if len(got) != 2 || !logPostHas(got[1], `<b>• Who:</b> <a href="tg://user?id=777000">Telegram</a> [<code>777000</code>]`, lines[1]) {
		t.Fatalf("v1 posts = %q", got)
	}
}
