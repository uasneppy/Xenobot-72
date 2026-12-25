//go:build testtools

package modules

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
)

func TestLogGroupServiceMessages(t *testing.T) {
	m := newMemberLog(t)
	admin := logTestUser("Admin")
	url := `<a href="` + showsUpJumpURL(m.chat.Id, 555) + `">`
	who := "<b>• Хто:</b> " + logWho(admin)
	// Ten events of a group and minute are posted and the rest summarised; each case has its own minute.
	tick := func() { m.now = m.now.Add(time.Minute) }

	t.Run("a new title says what it was", func(t *testing.T) {
		tick()
		if err := chats.EnsureChatInDb(m.chat.Id, "Old <name>"); err != nil {
			t.Fatal(err)
		}
		m.service(admin, func(msg *gotgbot.Message) { msg.NewChatTitle = "New <b>" })
		logWant(t, m.take(), "🏷️ #НАЗВА", who, "<b>• Було:</b> Old &lt;name&gt;", "<b>• Стало:</b> New &lt;b&gt;", url)
	})

	t.Run("photo changed and removed", func(t *testing.T) {
		tick()
		m.service(admin, func(msg *gotgbot.Message) { msg.NewChatPhoto = []gotgbot.PhotoSize{{}} })
		logWant(t, m.take(), "🖼 #ФОТО_ГРУПИ", "Нове фото групи", who)
		m.service(admin, func(msg *gotgbot.Message) { msg.DeleteChatPhoto = true })
		logWant(t, m.take(), "Фото групи прибрано")
	})

	t.Run("a pin names whose message, its words and links to it", func(t *testing.T) {
		tick()
		author := logTestUser("Author")
		long := strings.Repeat("а", 150)
		m.service(admin, func(msg *gotgbot.Message) {
			msg.PinnedMessage = gotgbot.Message{MessageId: 77, Chat: m.chat, From: &author, Text: long}
		})
		post := logWant(t, m.take(), "📌 #ЗАКРІП", who, "<b>• Автор:</b> "+logWho(author),
			"<b>• Текст:</b> "+strings.Repeat("а", 99)+"…", showsUpJumpURL(m.chat.Id, 77),
			fmt.Sprintf("#id%d #id%d", author.Id, admin.Id))
		if strings.Contains(post, strings.Repeat("а", 101)) {
			t.Fatalf("text not cut:\n%s", post)
		}
		m.service(admin, func(msg *gotgbot.Message) {
			msg.PinnedMessage = gotgbot.Message{MessageId: 78, Chat: m.chat, From: &author, Photo: []gotgbot.PhotoSize{{}}}
		})
		logWant(t, m.take(), "<b>• Текст:</b> [photo]")
		m.service(admin, func(msg *gotgbot.Message) {
			msg.PinnedMessage = gotgbot.InaccessibleMessage{Chat: m.chat, MessageId: 79}
		})
		logWant(t, m.take(), showsUpJumpURL(m.chat.Id, 79))
	})

	t.Run("an anonymous admin is not named", func(t *testing.T) {
		tick()
		anon := gotgbot.User{Id: lockdownGroupAnonymousBot, IsBot: true, FirstName: "Group"}
		m.service(anon, func(msg *gotgbot.Message) {
			msg.SenderChat = &gotgbot.Chat{Id: m.chat.Id, Type: "supergroup"}
			msg.PinnedMessage = gotgbot.Message{MessageId: 80, Chat: m.chat, From: &anon, SenderChat: &gotgbot.Chat{Id: m.chat.Id}, Text: "x"}
		})
		post := logWant(t, m.take(), "#ЗАКРІП")
		if strings.Contains(post, fmt.Sprint(lockdownGroupAnonymousBot)) {
			t.Fatalf("anonymous admin's ID:\n%s", post)
		}
	})

	t.Run("a channel that posts is named as a channel", func(t *testing.T) {
		tick()
		channel := gotgbot.Chat{Id: -1001234500001, Type: "channel", Title: "Some Channel"}
		m.service(gotgbot.User{Id: 136817688, IsBot: true, FirstName: "Channel"}, func(msg *gotgbot.Message) {
			msg.SenderChat = &channel
			msg.NewChatTitle = "T"
		})
		logWant(t, m.take(), "Some Channel [<code>-1001234500001</code>]", "#id1001234500001")
	})

	t.Run("the linked channel's pin and this bot's own messages post nothing", func(t *testing.T) {
		tick()
		m.service(gotgbot.User{Id: 777000, FirstName: "Telegram"}, func(msg *gotgbot.Message) {
			msg.PinnedMessage = gotgbot.Message{MessageId: 81, Chat: m.chat}
		})
		m.service(m.bot.User, func(msg *gotgbot.Message) { msg.NewChatTitle = "By the bot" })
		m.service(m.bot.User, func(msg *gotgbot.Message) {
			msg.PinnedMessage = gotgbot.Message{MessageId: 82, Chat: m.chat}
		})
		if posts := m.take(); len(posts) != 0 {
			t.Fatalf("posts = %q", posts)
		}
	})

	cases := []struct {
		name string
		edit func(*gotgbot.Message)
		want []string
	}{
		{"timer", func(msg *gotgbot.Message) {
			msg.MessageAutoDeleteTimerChanged = &gotgbot.MessageAutoDeleteTimerChanged{MessageAutoDeleteTime: 604800}
		}, []string{"⏲ #АВТОВИДАЛЕННЯ", "<b>• Тривалість:</b> 1 тиж."}},
		{"timer off", func(msg *gotgbot.Message) {
			msg.MessageAutoDeleteTimerChanged = &gotgbot.MessageAutoDeleteTimerChanged{}
		}, []string{"<b>• Тривалість:</b> вимкнено"}},
		{"topic created", func(msg *gotgbot.Message) {
			msg.ForumTopicCreated = &gotgbot.ForumTopicCreated{Name: "News <1>"}
		}, []string{"🗂 #ТЕМА", "Тему створено", "<b>• Назва:</b> News &lt;1&gt;"}},
		{"topic renamed", func(msg *gotgbot.Message) {
			msg.ForumTopicEdited = &gotgbot.ForumTopicEdited{Name: "Fresh"}
		}, []string{"Тему перейменовано", "<b>• Назва:</b> Fresh"}},
		{"topic icon", func(msg *gotgbot.Message) { msg.ForumTopicEdited = &gotgbot.ForumTopicEdited{} },
			[]string{"Значок теми змінено"}},
		{"topic closed", func(msg *gotgbot.Message) {
			msg.ForumTopicClosed = &gotgbot.ForumTopicClosed{}
			msg.ReplyToMessage = &gotgbot.Message{ForumTopicCreated: &gotgbot.ForumTopicCreated{Name: "Old topic"}}
		}, []string{"Тему закрито", "<b>• Назва:</b> Old topic"}},
		{"topic reopened", func(msg *gotgbot.Message) { msg.ForumTopicReopened = &gotgbot.ForumTopicReopened{} },
			[]string{"Тему відкрито знову"}},
		{"general hidden", func(msg *gotgbot.Message) { msg.GeneralForumTopicHidden = &gotgbot.GeneralForumTopicHidden{} },
			[]string{"Тему General приховано"}},
		{"general shown", func(msg *gotgbot.Message) { msg.GeneralForumTopicUnhidden = &gotgbot.GeneralForumTopicUnhidden{} },
			[]string{"Тему General показано"}},
		{"video scheduled", func(msg *gotgbot.Message) {
			msg.VideoChatScheduled = &gotgbot.VideoChatScheduled{StartDate: 1800000000}
		}, []string{"🎥 #ВІДЕОЧАТ", "Заплановано", "<b>• Початок:</b> 15.01.27, 10:00"}},
		{"video started", func(msg *gotgbot.Message) { msg.VideoChatStarted = &gotgbot.VideoChatStarted{} },
			[]string{"Почався"}},
		{"video ended", func(msg *gotgbot.Message) { msg.VideoChatEnded = &gotgbot.VideoChatEnded{Duration: 5400} },
			[]string{"Завершився", "<b>• Тривалість:</b> 1 год 30 хв"}},
		{"video invited", func(msg *gotgbot.Message) {
			users := make([]gotgbot.User, 12)
			for i := range users {
				users[i] = gotgbot.User{Id: int64(7000 + i), FirstName: fmt.Sprintf("P%d", i)}
			}
			msg.VideoChatParticipantsInvited = &gotgbot.VideoChatParticipantsInvited{Users: users}
		}, []string{"<b>• Запрошені:</b> ", "P9", "і ще 2"}},
		{"background", func(msg *gotgbot.Message) { msg.ChatBackgroundSet = &gotgbot.ChatBackground{} },
			[]string{"🎨 #ФОН"}},
		{"giveaway created", func(msg *gotgbot.Message) { msg.GiveawayCreated = &gotgbot.GiveawayCreated{PrizeStarCount: 500} },
			[]string{"🎁 #РОЗІГРАШ", "Розіграш створено", "<b>• Зірки:</b> 500"}},
		{"giveaway winners", func(msg *gotgbot.Message) {
			msg.GiveawayWinners = &gotgbot.GiveawayWinners{
				WinnerCount: 1, UnclaimedPrizeCount: 2, Winners: []gotgbot.User{{Id: 8001, FirstName: "Lucky"}},
			}
		}, []string{"Обрано переможців", "<b>• Кількість:</b> 1", "<b>• Не отримано:</b> 2", "Lucky"}},
		{"giveaway completed", func(msg *gotgbot.Message) {
			msg.GiveawayCompleted = &gotgbot.GiveawayCompleted{WinnerCount: 3}
		}, []string{"Розіграш завершено", "<b>• Кількість:</b> 3"}},
		{"gift", func(msg *gotgbot.Message) { msg.Gift = &gotgbot.GiftInfo{Gift: gotgbot.Gift{StarCount: 15}} },
			[]string{"🎁 #ПОДАРУНОК", "<b>• Зірки:</b> 15"}},
		{"unique gift", func(msg *gotgbot.Message) {
			msg.UniqueGift = &gotgbot.UniqueGiftInfo{Gift: gotgbot.UniqueGift{BaseName: "Cube", Number: 4}}
		}, []string{"унікальний", "<b>• Назва:</b> Cube #4"}},
		{"gift upgrade", func(msg *gotgbot.Message) {
			msg.GiftUpgradeSent = &gotgbot.GiftInfo{Gift: gotgbot.Gift{StarCount: 9}}
		}, []string{"покращення", "<b>• Зірки:</b> 9"}},
		{"paid messages", func(msg *gotgbot.Message) {
			msg.PaidMessagePriceChanged = &gotgbot.PaidMessagePriceChanged{PaidMessageStarCount: 25}
		}, []string{"💫 #ПЛАТНІ_ПОВІДОМЛЕННЯ", "<b>• Зірки:</b> 25"}},
		{"migration", func(msg *gotgbot.Message) { msg.MigrateToChatId = -1009990001 },
			[]string{"🔀 #МІГРАЦІЯ", "<b>• Новий ID:</b> <code>-1009990001</code>"}},
		{"checklist done", func(msg *gotgbot.Message) {
			msg.ChecklistTasksDone = &gotgbot.ChecklistTasksDone{
				ChecklistMessage:    &gotgbot.Message{MessageId: 90, Chat: m.chat},
				MarkedAsDoneTaskIds: []int64{1, 2}, MarkedAsNotDoneTaskIds: []int64{3},
			}
		}, []string{"☑️ #СПИСОК", "<b>• Виконано:</b> 2", "<b>• Знято:</b> 1", showsUpJumpURL(m.chat.Id, 90)}},
		{"checklist added", func(msg *gotgbot.Message) {
			msg.ChecklistTasksAdded = &gotgbot.ChecklistTasksAdded{Tasks: []gotgbot.ChecklistTask{{Text: "Buy <milk>"}}}
		}, []string{"До списку додано", "<b>• Завдання:</b> Buy &lt;milk&gt;"}},
		{"poll option added", func(msg *gotgbot.Message) {
			msg.PollOptionAdded = &gotgbot.PollOptionAdded{
				OptionText: "Yes<", PollMessage: gotgbot.InaccessibleMessage{Chat: m.chat, MessageId: 91},
			}
		}, []string{"📊 #ОПИТУВАННЯ", "<b>• Варіант:</b> Yes&lt;", showsUpJumpURL(m.chat.Id, 91)}},
		{"poll option deleted", func(msg *gotgbot.Message) {
			msg.PollOptionDeleted = &gotgbot.PollOptionDeleted{OptionText: "No"}
		}, []string{"Прибрано варіант", "<b>• Варіант:</b> No"}},
		{"community added", func(msg *gotgbot.Message) {
			msg.CommunityChatAdded = &gotgbot.CommunityChatAdded{Community: gotgbot.Community{Name: "Hive"}}
		}, []string{"🏘 #СПІЛЬНОТА", "<b>• Назва:</b> Hive"}},
		{"community joined", func(msg *gotgbot.Message) {
			msg.CommunityChatJoined = &gotgbot.CommunityChatJoined{Community: gotgbot.Community{Name: "Hive"}}
		}, []string{"Група приєдналася"}},
		{"community removed", func(msg *gotgbot.Message) { msg.CommunityChatRemoved = &gotgbot.CommunityChatRemoved{} },
			[]string{"Вилучено"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tick()
			m.service(admin, c.edit)
			logWant(t, m.take(), append([]string{who, fmt.Sprintf("#id%d", admin.Id)}, c.want...)...)
		})
	}

	t.Run("an ordinary message posts nothing", func(t *testing.T) {
		tick()
		m.service(admin, func(msg *gotgbot.Message) { msg.Text = "hello" })
		if posts := m.take(); len(posts) != 0 {
			t.Fatalf("posts = %q", posts)
		}
	})

	t.Run("the group category off posts nothing", func(t *testing.T) {
		tick()
		if err := logchannels.SetCategory(m.chat.Id, logchannels.CategoryChat, false); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := logchannels.SetCategory(m.chat.Id, logchannels.CategoryChat, true); err != nil {
				t.Fatal(err)
			}
		}()
		m.service(admin, func(msg *gotgbot.Message) { msg.NewChatTitle = "Quiet" })
		if posts := m.take(); len(posts) != 0 {
			t.Fatalf("posts = %q", posts)
		}
	})

	t.Run("an owner who left is left to chat_member while the bot is admin", func(t *testing.T) {
		tick()
		m.service(admin, func(msg *gotgbot.Message) { msg.ChatOwnerLeft = &gotgbot.ChatOwnerLeft{} })
		if posts := m.take(); len(posts) != 0 {
			t.Fatalf("posts = %q", posts)
		}
	})

	t.Run("owner changes are posted when the bot is no admin", func(t *testing.T) {
		tick()
		m.notAdmin()
		u := logTestUser("Heir")
		m.service(admin, func(msg *gotgbot.Message) { msg.ChatOwnerChanged = &gotgbot.ChatOwnerChanged{NewOwner: u} })
		logWant(t, m.take(), "👑 #ВЛАСНИК", "Власник змінився", "<b>• Новий власник:</b> "+logWho(u))
		m.service(admin, func(msg *gotgbot.Message) { msg.ChatOwnerLeft = &gotgbot.ChatOwnerLeft{NewOwner: &u} })
		logWant(t, m.take(), "Власник покинув групу", logWho(u))
	})
}

// logGroupLeftOut are the service fields of gotgbot.Message that are not logged, and why.
var logGroupLeftOut = map[string]string{
	"NewChatMembers":              "the member watchers log it",
	"LeftChatMember":              "the member watchers log it",
	"GroupChatCreated":            "no log channel can exist when a group is created",
	"SupergroupChatCreated":       "Telegram never delivers it",
	"ChannelChatCreated":          "Telegram never delivers it",
	"MigrateFromChatId":           "the new chat has no log channel; MigrateToChatId says it",
	"DirectMessagePriceChanged":   "about a channel's direct messages",
	"SuggestedPostApproved":       "suggested posts are about channels",
	"SuggestedPostApprovalFailed": "suggested posts are about channels",
	"SuggestedPostDeclined":       "suggested posts are about channels",
	"SuggestedPostPaid":           "suggested posts are about channels",
	"SuggestedPostRefunded":       "suggested posts are about channels",
	"SuccessfulPayment":           "payments are not about the group",
	"RefundedPayment":             "payments are not about the group",
	"PassportData":                "sent to a bot in private",
	"ConnectedWebsite":            "sent to a bot in private",
	"UsersShared":                 "sent to a bot in private",
	"ChatShared":                  "sent to a bot in private",
	"WriteAccessAllowed":          "about a member and a bot, not the group",
	"WebAppData":                  "sent to a bot in private",
	"ManagedBotCreated":           "about the bot's own private chat",
	"ProximityAlertTriggered":     "a live location alert, not a change of the group",
	"Giveaway":                    "a post, not a service message",
}

// Every field of gotgbot.Message is logged here, not a service message, or left out for a reason, so a
// gotgbot upgrade cannot bring a service message that nobody looked at.
func TestLogGroupCoversMessageFields(t *testing.T) {
	seen := map[string]int{}
	for _, row := range logGroupRows {
		for _, field := range row.fields {
			seen[field]++
			msg := deletionMessageWith(t, field)
			if got := logGroupRowOf(msg); got == nil || !slices.Contains(got.fields, field) {
				t.Errorf("a message with only %s matched no row of its own", field)
			}
		}
	}
	for field, reason := range logGroupLeftOut {
		seen[field]++
		if reason == "" {
			t.Errorf("%s is left out with no reason", field)
		}
		if logGroupRowOf(deletionMessageWith(t, field)) != nil {
			t.Errorf("%s is left out but matched a row", field)
		}
	}
	for _, field := range deletionContentFields {
		seen[field]++
		if logGroupRowOf(deletionMessageWith(t, field)) != nil {
			t.Errorf("content field %s matched a row", field)
		}
	}
	typ := reflect.TypeOf(gotgbot.Message{})
	for i := range typ.NumField() {
		if name := typ.Field(i).Name; seen[name] != 1 {
			t.Errorf("field %s is classified %d times, want once", name, seen[name])
		}
		delete(seen, typ.Field(i).Name)
	}
	for name := range seen {
		t.Errorf("%s is listed but is no field of gotgbot.Message", name)
	}
}
