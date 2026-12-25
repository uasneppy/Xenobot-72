package modules

import (
	"context"
	"html"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
)

// What the log says about the group itself: the service messages Telegram writes when somebody
// changes it. This bot's own are left out, since the command that made them posts for itself.

const (
	logPinnedRunes = 100
	logNamesMax    = 10
	logItemRunes   = 100
)

// logGroupNote is what one service message says, besides who did it.
type logGroupNote struct {
	icon, tag string
	// body is a log_w_* key, empty for none.
	body  string
	lines func(v logView) []logLine
	// link replaces the link to the service message; ids are the people the note is about.
	link string
	ids  []int64
	// newOwner is the owner the note announces; 0 for any other note.
	newOwner int64
}

// logGroupRow is one kind of service message. Fields are the gotgbot.Message fields it covers.
type logGroupRow struct {
	fields []string
	match  func(*gotgbot.Message) bool
	note   func(m *gotgbot.Message) logGroupNote
	// onlyNotAdmin marks what a chat_member or chat_boost update says when the bot is an
	// administrator; the service message is then the only word only when it is not.
	onlyNotAdmin bool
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

var logGroupRows = []logGroupRow{
	{fields: []string{"NewChatTitle"}, match: func(m *gotgbot.Message) bool { return m.NewChatTitle != "" }, note: logTitleNote},
	{
		fields: []string{"NewChatPhoto"}, match: func(m *gotgbot.Message) bool { return len(m.NewChatPhoto) > 0 },
		note: func(*gotgbot.Message) logGroupNote {
			return logGroupNote{icon: "🖼", tag: "log_t_photo", body: "log_w_photo_changed"}
		},
	},
	{
		fields: []string{"DeleteChatPhoto"}, match: func(m *gotgbot.Message) bool { return m.DeleteChatPhoto },
		note: func(*gotgbot.Message) logGroupNote {
			return logGroupNote{icon: "🖼", tag: "log_t_photo", body: "log_w_photo_removed"}
		},
	},
	{fields: []string{"PinnedMessage"}, match: func(m *gotgbot.Message) bool { return m.PinnedMessage != nil }, note: logPinNote},
	{
		fields: []string{"MessageAutoDeleteTimerChanged"},
		match:  func(m *gotgbot.Message) bool { return m.MessageAutoDeleteTimerChanged != nil },
		note: func(m *gotgbot.Message) logGroupNote {
			secs := m.MessageAutoDeleteTimerChanged.MessageAutoDeleteTime
			return logGroupNote{icon: "⏲", tag: "log_t_timer", lines: func(v logView) []logLine {
				value := html.EscapeString(logWord(v.Tr, "log_w_off", nil))
				if secs > 0 {
					value = v.span(secs)
				}
				return []logLine{{"log_l_duration", value}}
			}}
		},
	},
	{
		fields: []string{"ForumTopicCreated"}, match: func(m *gotgbot.Message) bool { return m.ForumTopicCreated != nil },
		note: func(m *gotgbot.Message) logGroupNote {
			return logTopicNote("log_w_topic_created", m.ForumTopicCreated.Name)
		},
	},
	{
		fields: []string{"ForumTopicEdited"}, match: func(m *gotgbot.Message) bool { return m.ForumTopicEdited != nil },
		note: func(m *gotgbot.Message) logGroupNote {
			if name := m.ForumTopicEdited.Name; name != "" {
				return logTopicNote("log_w_topic_renamed", name)
			}
			return logTopicNote("log_w_topic_icon", logTopicName(m))
		},
	},
	{
		fields: []string{"ForumTopicClosed"}, match: func(m *gotgbot.Message) bool { return m.ForumTopicClosed != nil },
		note: func(m *gotgbot.Message) logGroupNote { return logTopicNote("log_w_topic_closed", logTopicName(m)) },
	},
	{
		fields: []string{"ForumTopicReopened"}, match: func(m *gotgbot.Message) bool { return m.ForumTopicReopened != nil },
		note: func(m *gotgbot.Message) logGroupNote { return logTopicNote("log_w_topic_reopened", logTopicName(m)) },
	},
	{
		fields: []string{"GeneralForumTopicHidden"},
		match:  func(m *gotgbot.Message) bool { return m.GeneralForumTopicHidden != nil },
		note:   func(*gotgbot.Message) logGroupNote { return logTopicNote("log_w_general_hidden", "") },
	},
	{
		fields: []string{"GeneralForumTopicUnhidden"},
		match:  func(m *gotgbot.Message) bool { return m.GeneralForumTopicUnhidden != nil },
		note:   func(*gotgbot.Message) logGroupNote { return logTopicNote("log_w_general_shown", "") },
	},
	{
		fields: []string{"VideoChatScheduled"}, match: func(m *gotgbot.Message) bool { return m.VideoChatScheduled != nil },
		note: func(m *gotgbot.Message) logGroupNote {
			start := m.VideoChatScheduled.StartDate
			return logVideoNote("log_w_video_scheduled", func(v logView) []logLine {
				return []logLine{{"log_l_start", v.time(time.Unix(start, 0))}}
			})
		},
	},
	{
		fields: []string{"VideoChatStarted"}, match: func(m *gotgbot.Message) bool { return m.VideoChatStarted != nil },
		note: func(*gotgbot.Message) logGroupNote { return logVideoNote("log_w_video_started", nil) },
	},
	{
		fields: []string{"VideoChatEnded"}, match: func(m *gotgbot.Message) bool { return m.VideoChatEnded != nil },
		note: func(m *gotgbot.Message) logGroupNote {
			secs := m.VideoChatEnded.Duration
			return logVideoNote("log_w_video_ended", func(v logView) []logLine {
				return []logLine{{"log_l_duration", logLength(v.Tr, secs)}}
			})
		},
	},
	{
		fields: []string{"VideoChatParticipantsInvited"},
		match:  func(m *gotgbot.Message) bool { return m.VideoChatParticipantsInvited != nil },
		note: func(m *gotgbot.Message) logGroupNote {
			users := slices.Clone(m.VideoChatParticipantsInvited.Users)
			return logVideoNote("log_w_video_invited", func(v logView) []logLine {
				return []logLine{{"log_l_invited", logUserList(v, users)}}
			})
		},
	},
	{
		fields: []string{"ChatBackgroundSet"}, match: func(m *gotgbot.Message) bool { return m.ChatBackgroundSet != nil },
		note: func(*gotgbot.Message) logGroupNote {
			return logGroupNote{icon: "🎨", tag: "log_t_background", body: "log_w_background"}
		},
	},
	{
		fields: []string{"GiveawayCreated"}, match: func(m *gotgbot.Message) bool { return m.GiveawayCreated != nil },
		note: func(m *gotgbot.Message) logGroupNote {
			return logGiveawayNote("log_w_giveaway_created", nil, logCountLine("log_l_stars", m.GiveawayCreated.PrizeStarCount))
		},
	},
	{
		fields: []string{"GiveawayWinners"}, match: func(m *gotgbot.Message) bool { return m.GiveawayWinners != nil },
		note: func(m *gotgbot.Message) logGroupNote {
			g := *m.GiveawayWinners
			users := slices.Clone(g.Winners)
			return logGiveawayNote("log_w_giveaway_winners", nil,
				logCountLine("log_l_count", g.WinnerCount), logCountLine("log_l_unclaimed", g.UnclaimedPrizeCount),
				logCountLine("log_l_stars", g.PrizeStarCount),
				func(v logView) logLine { return logLine{"log_l_winners", logUserList(v, users)} })
		},
	},
	{
		fields: []string{"GiveawayCompleted"}, match: func(m *gotgbot.Message) bool { return m.GiveawayCompleted != nil },
		note: func(m *gotgbot.Message) logGroupNote {
			g := m.GiveawayCompleted
			return logGiveawayNote("log_w_giveaway_completed", g.GiveawayMessage,
				logCountLine("log_l_count", g.WinnerCount), logCountLine("log_l_unclaimed", g.UnclaimedPrizeCount))
		},
	},
	{
		fields: []string{"Gift"}, match: func(m *gotgbot.Message) bool { return m.Gift != nil },
		note: func(m *gotgbot.Message) logGroupNote {
			return logGiftNote("log_w_gift_sent", logCountLine("log_l_stars", m.Gift.Gift.StarCount))
		},
	},
	{
		fields: []string{"UniqueGift"}, match: func(m *gotgbot.Message) bool { return m.UniqueGift != nil },
		note: func(m *gotgbot.Message) logGroupNote {
			name := m.UniqueGift.Gift.BaseName + " #" + strconv.FormatInt(m.UniqueGift.Gift.Number, 10)
			return logGiftNote("log_w_gift_unique", func(logView) logLine {
				return logLine{"log_l_title", logText(name, logItemRunes)}
			})
		},
	},
	{
		fields: []string{"GiftUpgradeSent"}, match: func(m *gotgbot.Message) bool { return m.GiftUpgradeSent != nil },
		note: func(m *gotgbot.Message) logGroupNote {
			return logGiftNote("log_w_gift_upgrade", logCountLine("log_l_stars", m.GiftUpgradeSent.Gift.StarCount))
		},
	},
	{
		fields: []string{"PaidMessagePriceChanged"},
		match:  func(m *gotgbot.Message) bool { return m.PaidMessagePriceChanged != nil },
		note: func(m *gotgbot.Message) logGroupNote {
			stars := m.PaidMessagePriceChanged.PaidMessageStarCount
			return logGroupNote{icon: "💫", tag: "log_t_paid", body: "log_w_price_set", lines: func(v logView) []logLine {
				value := strconv.FormatInt(stars, 10)
				if stars == 0 {
					value = html.EscapeString(logWord(v.Tr, "log_w_off", nil))
				}
				return []logLine{{"log_l_stars", value}}
			}}
		},
	},
	{
		fields: []string{"ChatOwnerLeft"}, match: func(m *gotgbot.Message) bool { return m.ChatOwnerLeft != nil },
		note: func(m *gotgbot.Message) logGroupNote {
			return logOwnerNote("log_w_owner_left", m.ChatOwnerLeft.NewOwner)
		},
		onlyNotAdmin: true,
	},
	{
		fields: []string{"ChatOwnerChanged"}, match: func(m *gotgbot.Message) bool { return m.ChatOwnerChanged != nil },
		note: func(m *gotgbot.Message) logGroupNote {
			owner := m.ChatOwnerChanged.NewOwner
			return logOwnerNote("log_w_owner_changed", &owner)
		},
	},
	{
		fields: []string{"MigrateToChatId"}, match: func(m *gotgbot.Message) bool { return m.MigrateToChatId != 0 },
		note: func(m *gotgbot.Message) logGroupNote {
			id := m.MigrateToChatId
			return logGroupNote{icon: "🔀", tag: "log_t_migration", body: "log_w_migrated", lines: func(logView) []logLine {
				return []logLine{{"log_l_new_id", logCode(id)}}
			}}
		},
	},
	{
		fields: []string{"ChecklistTasksDone"}, match: func(m *gotgbot.Message) bool { return m.ChecklistTasksDone != nil },
		note: func(m *gotgbot.Message) logGroupNote {
			done := m.ChecklistTasksDone
			n := logChecklistNote("log_w_checklist_done", done.ChecklistMessage, nil)
			n.lines = logLines(logCountLine("log_l_done", int64(len(done.MarkedAsDoneTaskIds))),
				logCountLine("log_l_undone", int64(len(done.MarkedAsNotDoneTaskIds))))
			return n
		},
	},
	{
		fields: []string{"ChecklistTasksAdded"}, match: func(m *gotgbot.Message) bool { return m.ChecklistTasksAdded != nil },
		note: func(m *gotgbot.Message) logGroupNote {
			added := m.ChecklistTasksAdded
			texts := make([]string, len(added.Tasks))
			for i, task := range added.Tasks {
				texts[i] = task.Text
			}
			return logChecklistNote("log_w_checklist_added", added.ChecklistMessage, func(v logView) []logLine {
				return []logLine{{"log_l_tasks", logList(v, len(texts), func(i int) string { return logText(texts[i], logItemRunes) })}}
			})
		},
	},
	{
		fields: []string{"PollOptionAdded"}, match: func(m *gotgbot.Message) bool { return m.PollOptionAdded != nil },
		note: func(m *gotgbot.Message) logGroupNote {
			return logPollNote("log_w_poll_added", m.PollOptionAdded.OptionText, m.PollOptionAdded.PollMessage)
		},
	},
	{
		fields: []string{"PollOptionDeleted"}, match: func(m *gotgbot.Message) bool { return m.PollOptionDeleted != nil },
		note: func(m *gotgbot.Message) logGroupNote {
			return logPollNote("log_w_poll_deleted", m.PollOptionDeleted.OptionText, m.PollOptionDeleted.PollMessage)
		},
	},
	{
		fields: []string{"CommunityChatAdded"}, match: func(m *gotgbot.Message) bool { return m.CommunityChatAdded != nil },
		note: func(m *gotgbot.Message) logGroupNote {
			return logCommunityNote("log_w_community_added", m.CommunityChatAdded.Community.Name)
		},
	},
	{
		fields: []string{"CommunityChatJoined"}, match: func(m *gotgbot.Message) bool { return m.CommunityChatJoined != nil },
		note: func(m *gotgbot.Message) logGroupNote {
			return logCommunityNote("log_w_community_joined", m.CommunityChatJoined.Community.Name)
		},
	},
	{
		fields: []string{"CommunityChatRemoved"}, match: func(m *gotgbot.Message) bool { return m.CommunityChatRemoved != nil },
		note: func(*gotgbot.Message) logGroupNote { return logCommunityNote("log_w_community_removed", "") },
	},
	{
		fields: []string{"BoostAdded"}, match: func(m *gotgbot.Message) bool { return m.BoostAdded != nil },
		note: func(m *gotgbot.Message) logGroupNote {
			count := m.BoostAdded.BoostCount
			return logGroupNote{icon: "🚀", tag: "log_t_boost", body: "log_w_boost_added", lines: logLines(logCountLine("log_l_count", count))}
		},
		onlyNotAdmin: true,
	},
}

func logLines(lines ...func(logView) logLine) func(logView) []logLine {
	return func(v logView) []logLine {
		out := make([]logLine, len(lines))
		for i, line := range lines {
			out[i] = line(v)
		}
		return out
	}
}

// logCountLine is a number under key; nothing for zero.
func logCountLine(key string, n int64) func(logView) logLine {
	return func(logView) logLine {
		if n <= 0 {
			return logLine{}
		}
		return logLine{key, strconv.FormatInt(n, 10)}
	}
}

// logList is at most logNamesMax of n items, then how many are left.
func logList(v logView, n int, item func(int) string) string {
	items := make([]string, min(n, logNamesMax))
	for i := range items {
		items[i] = item(i)
	}
	out := strings.Join(items, ", ")
	if n > logNamesMax {
		out += " " + html.EscapeString(logWord(v.Tr, "log_w_and_more", i18n.TranslationParams{"n": n - logNamesMax}))
	}
	return out
}

func logUserList(v logView, users []gotgbot.User) string {
	return logList(v, len(users), func(i int) string { return logUser(&users[i]) })
}

func logTitleNote(m *gotgbot.Message) logGroupNote {
	title := m.NewChatTitle
	// Read in the handler, before the users tracker stores the new one.
	was := chats.GetChatSettings(m.Chat.Id).ChatName
	if was == title {
		was = ""
	}
	return logGroupNote{icon: "🏷️", tag: "log_t_title", lines: func(logView) []logLine {
		return []logLine{{"log_l_was", logText(was, logTitleRunes*2)}, {"log_l_now", logText(title, logTitleRunes*2)}}
	}}
}

func logPinNote(m *gotgbot.Message) logGroupNote {
	n := logGroupNote{icon: "📌", tag: "log_t_pin", link: logMessageURL(&m.Chat, m.PinnedMessage.GetMessageId())}
	pinned, ok := m.PinnedMessage.(gotgbot.Message)
	if !ok {
		return n
	}
	var author func(logView) (string, int64)
	switch {
	case pinned.SenderChat != nil && pinned.SenderChat.Id == m.Chat.Id:
		author = func(v logView) (string, int64) { return logActor{Anonymous: true}.html(v), 0 }
	case pinned.SenderChat != nil:
		sender := *pinned.SenderChat
		author = func(logView) (string, int64) { return logChatName(sender.Id, sender.Title, sender.Username), sender.Id }
		n.ids = []int64{sender.Id}
	case pinned.From != nil:
		by := logActorFrom(*pinned.From)
		author = func(v logView) (string, int64) { return by.html(v), by.id() }
		n.ids = []int64{by.id()}
	}
	line := logPinnedText(&pinned)
	n.lines = func(v logView) []logLine {
		var out []logLine
		if author != nil {
			value, _ := author(v)
			out = append(out, logLine{"log_l_author", value})
		}
		return append(out, line)
	}
	return n
}

// logPinnedText is the start of a pinned message, or what it holds when it has no words.
func logPinnedText(m *gotgbot.Message) logLine {
	text := m.GetText()
	if text == "" {
		text = chatLogMediaTag(m)
	}
	return logLine{"log_l_text", logText(text, logPinnedRunes)}
}

// logTopicName is the name a topic was made with: a later message of the topic replies to the
// message that created it.
func logTopicName(m *gotgbot.Message) string {
	if r := m.ReplyToMessage; r != nil && r.ForumTopicCreated != nil {
		return r.ForumTopicCreated.Name
	}
	return ""
}

func logTopicNote(body, name string) logGroupNote {
	return logGroupNote{icon: "🗂", tag: "log_t_topic", body: body, lines: func(logView) []logLine {
		return []logLine{{"log_l_title", logText(name, logItemRunes)}}
	}}
}

// logLength is how long something lasted, escaped: "<1" minute under a minute, then whole minutes,
// hours and minutes, and from a day on days and hours. punishDurationLabel takes the largest even
// unit, so it would say "62 minutes" for 3725 s.
func logLength(tr *i18n.Translator, secs int64) string {
	word := func(unit string, n any) string {
		return logWord(tr, "staff_act_duration_"+unit, i18n.TranslationParams{"n": n})
	}
	if secs < 60 {
		return html.EscapeString(word("minutes", "<1"))
	}
	minutes := (secs + 30) / 60
	hours, minutes := minutes/60, minutes%60
	var parts []string
	if hours >= 24 {
		// The nearest hour; minutes say nothing next to days.
		hours = (secs + 1800) / 3600
		parts = append(parts, word("days", hours/24))
		hours, minutes = hours%24, 0
	}
	if hours > 0 {
		parts = append(parts, word("hours", hours))
	}
	if minutes > 0 {
		parts = append(parts, word("minutes", minutes))
	}
	return html.EscapeString(strings.Join(parts, " "))
}

func logVideoNote(body string, lines func(logView) []logLine) logGroupNote {
	return logGroupNote{icon: "🎥", tag: "log_t_video", body: body, lines: lines}
}

func logGiveawayNote(body string, post *gotgbot.Message, lines ...func(logView) logLine) logGroupNote {
	n := logGroupNote{icon: "🎁", tag: "log_t_giveaway", body: body, lines: logLines(lines...)}
	if post != nil {
		n.link = logMessageURL(&post.Chat, post.MessageId)
	}
	return n
}

func logGiftNote(body string, line func(logView) logLine) logGroupNote {
	return logGroupNote{icon: "🎁", tag: "log_t_gift", body: body, lines: logLines(line)}
}

func logOwnerNote(body string, owner *gotgbot.User) logGroupNote {
	n := logGroupNote{icon: "👑", tag: "log_t_owner", body: body}
	if owner != nil {
		u := *owner
		if body == "log_w_owner_changed" {
			n.newOwner = u.Id
		}
		n.ids = []int64{u.Id}
		n.lines = func(logView) []logLine { return []logLine{{"log_l_new_owner", logUser(&u)}} }
	}
	return n
}

func logChecklistNote(body string, list *gotgbot.Message, lines func(logView) []logLine) logGroupNote {
	n := logGroupNote{icon: "☑️", tag: "log_t_checklist", body: body, lines: lines}
	if list != nil {
		n.link = logMessageURL(&list.Chat, list.MessageId)
	}
	return n
}

func logPollNote(body, option string, poll gotgbot.MaybeInaccessibleMessage) logGroupNote {
	n := logGroupNote{icon: "📊", tag: "log_t_poll", body: body, lines: func(logView) []logLine {
		return []logLine{{"log_l_option", logText(option, logItemRunes)}}
	}}
	if poll != nil {
		chat := poll.GetChat()
		n.link = logMessageURL(&chat, poll.GetMessageId())
	}
	return n
}

func logCommunityNote(body, name string) logGroupNote {
	return logGroupNote{icon: "🏘", tag: "log_t_community", body: body, lines: func(logView) []logLine {
		return []logLine{{"log_l_title", logText(name, logItemRunes)}}
	}}
}

func logGroupRowOf(msg *gotgbot.Message) *logGroupRow {
	for i := range logGroupRows {
		if logGroupRows[i].match(msg) {
			return &logGroupRows[i]
		}
	}
	return nil
}

func init() {
	logWatchers = append(logWatchers,
		handlers.NewMessage(func(m *gotgbot.Message) bool { return logGroupRowOf(m) != nil }, logOnGroupMessage).
			SetAllowBot(true))
}

func logOnGroupMessage(b *gotgbot.Bot, ctx *ext.Context) (err error) {
	err = ext.ContinueGroups
	defer error_handling.RecoverFromPanic("logOnGroupMessage", "LogEvents")

	msg := ctx.EffectiveMessage
	// This bot's own changes are posted by the commands that make them, and a pin of the linked
	// channel's post is Telegram's, not somebody's.
	if !logGroupChat(msg.Chat) || (msg.From != nil && msg.From.Id == b.Id) ||
		(msg.PinnedMessage != nil && msg.From != nil && msg.From.Id == 777000) {
		return err
	}
	row := logGroupRowOf(msg)
	chat, note := msg.Chat, row.note(msg)
	// Stored now, after the note read the old one: the users tracker writes it only every few minutes,
	// so the next rename would name a title long gone.
	if msg.NewChatTitle != "" {
		_ = chats.EnsureChatInDb(chat.Id, msg.NewChatTitle) // it logs its own failure
	}
	by := logServiceActor(b, msg)
	url := logMessageURL(&chat, msg.MessageId)
	post := func() {
		logEvent(b, &chat, logchannels.CategoryChat, logKindChat, func(v logView) logPost {
			return note.post(v, url, by)
		})
	}
	switch {
	case note.newOwner != 0:
		logOwnerOnce(chat, logchannels.CategoryChat, note.newOwner, post)
		return err
	case !row.onlyNotAdmin:
		post()
		return err
	}
	logLater(chat, logchannels.CategoryChat, logKindChat, func(context.Context) {
		if !chat_status.IsBotAdmin(b, nil, &chat) {
			post()
		}
	})
	return err
}

// logServiceActor is who sent a service message: a channel or an anonymous admin is told apart from
// a person. The returned func asks Telegram, so it runs only where a post is built.
func logServiceActor(b *gotgbot.Bot, msg *gotgbot.Message) func(logView) (string, int64) {
	chatID := msg.Chat.Id
	if sender := msg.SenderChat; sender != nil && sender.Id != chatID {
		channel := *sender
		return func(logView) (string, int64) {
			return logChatName(channel.Id, channel.Title, channel.Username), channel.Id
		}
	}
	var by logActor
	switch {
	case msg.SenderChat != nil:
		by = logActor{Anonymous: true}
	case msg.From != nil:
		by = logActorFrom(*msg.From)
	}
	return func(v logView) (string, int64) {
		shown := logShownActor(b, chatID, by)
		return shown.html(v), shown.id()
	}
}

func (n logGroupNote) post(v logView, url string, by func(logView) (string, int64)) logPost {
	who, id := by(v)
	p := logPost{Icon: n.icon, Tag: n.tag, Link: url, IDs: append(slices.Clone(n.ids), id)}
	if n.link != "" {
		p.Link = n.link
	}
	if n.body != "" {
		p.Body = html.EscapeString(logWord(v.Tr, n.body, nil))
	}
	p.Lines = []logLine{{"log_l_who", who}}
	if n.lines != nil {
		p.Lines = append(p.Lines, n.lines(v)...)
	}
	return p
}
