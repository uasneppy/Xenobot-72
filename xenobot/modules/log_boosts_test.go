//go:build testtools

package modules

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
)

func TestLogBoosts(t *testing.T) {
	m := newMemberLog(t)
	u := logTestUser("Booster")

	m.deliver(&gotgbot.Update{ChatBoost: &gotgbot.ChatBoostUpdated{Chat: m.chat, Boost: gotgbot.ChatBoost{
		BoostId: "a", AddDate: 1, ExpirationDate: 1800000000, Source: gotgbot.ChatBoostSourcePremium{User: u},
	}}})
	logWant(t, m.take(), "🚀 #БУСТ", "<b>• Хто:</b> "+logWho(u), "<b>• Джерело:</b> Premium",
		"<b>• До:</b> 15.01.27, 10:00", fmt.Sprintf("#id%d", u.Id))

	// A giveaway boost nobody has claimed has nobody to name.
	m.deliver(&gotgbot.Update{ChatBoost: &gotgbot.ChatBoostUpdated{Chat: m.chat, Boost: gotgbot.ChatBoost{
		BoostId: "b", AddDate: 2, Source: gotgbot.ChatBoostSourceGiveaway{IsUnclaimed: true},
	}}})
	post := logWant(t, m.take(), "🚀 #БУСТ", "<b>• Джерело:</b> розіграш")
	if strings.Contains(post, "Хто") || strings.Contains(post, "#id") {
		t.Fatalf("an unclaimed boost names somebody:\n%s", post)
	}

	m.now = m.now.Add(time.Minute)
	m.deliver(&gotgbot.Update{RemovedChatBoost: &gotgbot.ChatBoostRemoved{
		Chat: m.chat, BoostId: "a", RemoveDate: 3, Source: gotgbot.ChatBoostSourceGiftCode{User: u},
	}})
	logWant(t, m.take(), "📉 #БУСТ_ЗНЯТО", logWho(u), "подарунковий код")

	channel := gotgbot.Chat{Id: -1001234500002, Type: "channel", Title: "C"}
	m.deliver(&gotgbot.Update{ChatBoost: &gotgbot.ChatBoostUpdated{Chat: channel, Boost: gotgbot.ChatBoost{
		Source: gotgbot.ChatBoostSourcePremium{User: u},
	}}})
	if posts := m.take(); len(posts) != 0 {
		t.Fatalf("a channel's boost posted %q", posts)
	}

	// The BoostAdded message is the only word of a boost when the bot is no administrator.
	added := func(msg *gotgbot.Message) { msg.BoostAdded = &gotgbot.ChatBoostAdded{BoostCount: 2} }
	m.service(u, added)
	if posts := m.take(); len(posts) != 0 {
		t.Fatalf("an administrator bot posted %q from the service message", posts)
	}
	m.now = m.now.Add(time.Minute)
	m.notAdmin()
	m.service(u, added)
	logWant(t, m.take(), "🚀 #БУСТ", logWho(u), "<b>• Кількість:</b> 2")

	if err := logchannels.SetCategory(m.chat.Id, logchannels.CategoryChat, false); err != nil {
		t.Fatal(err)
	}
	m.deliver(&gotgbot.Update{ChatBoost: &gotgbot.ChatBoostUpdated{Chat: m.chat, Boost: gotgbot.ChatBoost{
		Source: gotgbot.ChatBoostSourcePremium{User: u},
	}}})
	if posts := m.take(); len(posts) != 0 {
		t.Fatalf("posts = %q", posts)
	}
}

func TestLogBotRights(t *testing.T) {
	m := newMemberLog(t)
	admin := logTestUser("Admin")
	bot := m.bot.User
	member := gotgbot.ChatMemberMember{User: bot}
	left := gotgbot.ChatMemberLeft{User: bot}
	adm := func(edit func(*gotgbot.ChatMemberAdministrator)) gotgbot.ChatMemberAdministrator {
		a := gotgbot.ChatMemberAdministrator{User: bot, CanDeleteMessages: true, CanRestrictMembers: true}
		if edit != nil {
			edit(&a)
		}
		return a
	}
	change := func(by gotgbot.User, old, new gotgbot.ChatMember) []string {
		m.now = m.now.Add(time.Minute)
		m.deliver(&gotgbot.Update{MyChatMember: &gotgbot.ChatMemberUpdated{
			Chat: m.chat, From: by, Date: 1, OldChatMember: old, NewChatMember: new,
		}})
		return m.take()
	}

	logWant(t, change(admin, left, member), "🤖 #ПРАВА_БОТА", "Бота додали", "<b>• Хто:</b> "+logWho(admin),
		fmt.Sprintf("#id%d", admin.Id))
	logWant(t, change(admin, member, adm(nil)), "Бот став адміном",
		"<b>• Надано:</b> Видалення повідомлень, Блокування учасників")
	logWant(t, change(admin, adm(nil), adm(func(a *gotgbot.ChatMemberAdministrator) {
		a.CanDeleteMessages, a.CanPinMessages = false, true
	})), "Права бота змінено", "<b>• Надано:</b> Закріплення повідомлень", "<b>• Забрано:</b> Видалення повідомлень")
	logWant(t, change(admin, adm(nil), member), "Бот більше не адмін", "<b>• Забрано:</b> Видалення")
	logWant(t, change(admin, member, gotgbot.ChatMemberRestricted{User: bot, IsMember: true}), "Бота обмежили",
		"<b>• Забрано:</b> Надсилання повідомлень")
	logWant(t, change(admin, member, left), "Бота прибрали", logWho(admin))
	logWant(t, change(admin, adm(nil), gotgbot.ChatMemberBanned{User: bot}), "Бота прибрали")

	if posts := change(admin, adm(nil), adm(func(a *gotgbot.ChatMemberAdministrator) { a.CustomTitle = "x" })); len(posts) != 0 {
		t.Fatalf("a title of the bot posted %q", posts)
	}

	anon := gotgbot.User{Id: lockdownGroupAnonymousBot, IsBot: true, FirstName: "Group"}
	post := logWant(t, change(anon, member, adm(nil)), "Бот став адміном")
	if strings.Contains(post, fmt.Sprint(lockdownGroupAnonymousBot)) {
		t.Fatalf("anonymous admin's ID:\n%s", post)
	}

	private := gotgbot.Chat{Id: admin.Id, Type: "private"}
	m.deliver(&gotgbot.Update{MyChatMember: &gotgbot.ChatMemberUpdated{
		Chat: private, From: admin, Date: 1, OldChatMember: member, NewChatMember: left,
	}})
	if posts := m.take(); len(posts) != 0 {
		t.Fatalf("a private chat posted %q", posts)
	}
}
