//go:build testtools

package modules

import (
	"context"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/locks"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/trustedlinks"
)

func trustLinks(t *testing.T, chatID int64, entries ...string) {
	t.Helper()
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatTrustedLink{})
	})
	for _, entry := range entries {
		if _, err := trustedlinks.Add(context.Background(), chatID, entry, 1); err != nil {
			t.Fatal(err)
		}
	}
}

// trustedLinkMessage is text written as one URL entity, or a text_link when target is set.
func trustedLinkMessage(chat gotgbot.Chat, text, target string) *gotgbot.Message {
	entity := gotgbot.MessageEntity{Type: "url", Length: int64(len(text))}
	if target != "" {
		entity.Type, entity.Url = "text_link", target
	}
	return &gotgbot.Message{Chat: chat, Text: text, Entities: []gotgbot.MessageEntity{entity}}
}

// TestLinksTrustedForms holds that every form of link a message can carry must lead somewhere
// trusted, and that one which cannot be read is not.
func TestLinksTrustedForms(t *testing.T) {
	chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup"}
	trustLinks(t, chat.Id, "trusted.com", "t.me/goodchannel")
	const good, bad = "https://trusted.com/a", "https://evil.com"
	button := func(url string) *gotgbot.InlineKeyboardMarkup {
		return &gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{{{Text: "open", Url: url}}}}
	}
	other := &gotgbot.ExternalReplyInfo{Chat: &gotgbot.Chat{Id: -100999, Type: "channel"}}
	linkEntities := func(s string) []gotgbot.MessageEntity {
		return []gotgbot.MessageEntity{{Type: "url", Length: int64(len(s))}}
	}
	with := func(set func(*gotgbot.Message)) *gotgbot.Message {
		msg := trustedLinkMessage(chat, good, "")
		set(msg)
		return msg
	}
	for name, msg := range map[string]*gotgbot.Message{
		"url":           trustedLinkMessage(chat, good, ""),
		"trailing stop": {Chat: chat, Text: "see " + good + ".", Entities: []gotgbot.MessageEntity{{Type: "url", Offset: 4, Length: int64(len(good))}}},
		"hidden link":   trustedLinkMessage(chat, "here", good),
		"telegram":      trustedLinkMessage(chat, "t.me/goodchannel/4", ""),
		"caption":       {Chat: chat, Caption: good, CaptionEntities: linkEntities(good)},
		"button":        with(func(m *gotgbot.Message) { m.ReplyMarkup = button(good) }),
		"preview":       with(func(m *gotgbot.Message) { m.LinkPreviewOptions = &gotgbot.LinkPreviewOptions{Url: good} }),
		"foreign quote": with(func(m *gotgbot.Message) {
			m.ExternalReply, m.Quote = other, &gotgbot.TextQuote{Text: good, Entities: linkEntities(good)}
		}),
		"poll":           {Chat: chat, Poll: &gotgbot.Poll{Question: good, QuestionEntities: linkEntities(good)}},
		"rich":           {Chat: chat, RichMessage: &gotgbot.RichMessage{Blocks: []gotgbot.RichBlock{gotgbot.RichBlockParagraph{Text: gotgbot.RichTextUrl{Url: good, Text: gotgbot.RichTextString("x")}}}}},
		"two good links": with(func(m *gotgbot.Message) { m.ReplyMarkup = button("https://t.me/goodchannel") }),
	} {
		if !linksTrusted(msg) {
			t.Errorf("%s: a message of trusted links is not trusted", name)
		}
	}
	for name, msg := range map[string]*gotgbot.Message{
		"no link":        {Chat: chat, Text: "hello"},
		"other host":     trustedLinkMessage(chat, bad, ""),
		"userinfo":       trustedLinkMessage(chat, "https://trusted.com@evil.com", ""),
		"suffix":         trustedLinkMessage(chat, "trusted.com.evil.com", ""),
		"hidden target":  trustedLinkMessage(chat, good, bad),
		"empty target":   {Chat: chat, Text: "here", Entities: []gotgbot.MessageEntity{{Type: "text_link", Length: 4}}},
		"broken offsets": {Chat: chat, Text: "x", Entities: []gotgbot.MessageEntity{{Type: "url", Offset: 40, Length: 4}}},
		"tg":             trustedLinkMessage(chat, "here", "tg://resolve?domain=goodchannel"),
		"written too":    {Chat: chat, Text: good + " https://evil.com", Entities: linkEntities(good)},
		"button":         with(func(m *gotgbot.Message) { m.ReplyMarkup = button(bad) }),
		"login button": with(func(m *gotgbot.Message) {
			m.ReplyMarkup = &gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{{{Text: "in", LoginUrl: &gotgbot.LoginUrl{Url: bad}}}}}
		}),
		"preview": with(func(m *gotgbot.Message) { m.LinkPreviewOptions = &gotgbot.LinkPreviewOptions{Url: bad} }),
		"foreign quote": with(func(m *gotgbot.Message) {
			m.ExternalReply, m.Quote = other, &gotgbot.TextQuote{Text: bad, Entities: linkEntities(bad)}
		}),
		"poll option": with(func(m *gotgbot.Message) {
			m.Poll = &gotgbot.Poll{Question: "?", Options: []gotgbot.PollOption{{Text: bad, TextEntities: linkEntities(bad)}}}
		}),
		"rich":        {Chat: chat, RichMessage: &gotgbot.RichMessage{Blocks: []gotgbot.RichBlock{gotgbot.RichBlockParagraph{Text: gotgbot.RichTextUrl{Url: bad, Text: gotgbot.RichTextString(good)}}}}},
		"rich unread": {Chat: chat, RichMessage: &gotgbot.RichMessage{Blocks: []gotgbot.RichBlock{gotgbot.RichBlockParagraph{Text: gotgbot.RichTextUrl{Text: gotgbot.RichTextString("x")}}}}},
	} {
		if linksTrusted(msg) {
			t.Errorf("%s: trusted", name)
		}
	}
	unlisted := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup"}
	if linksTrusted(trustedLinkMessage(unlisted, good, "")) {
		t.Error("a group without a list trusts a link")
	}
}

// TestTrustedLinksURLLock proves the url lock spares a message of trusted links and deletes the
// rest, and that no other lock asks the list.
func TestTrustedLinksURLLock(t *testing.T) {
	client := newModuleBotClient()
	client.responses["getChatAdministrators"] = []byte(
		`[{"status":"administrator","user":{"id":999,"is_bot":true,"first_name":"Xenobot-72"},"can_delete_messages":true}]`)
	bot := newModuleTestBot(client)
	chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Lock Chat"}
	lockGoldenCleanup(t, chat.Id)
	trustLinks(t, chat.Id, "trusted.com")
	if err := locks.UpdateLock(chat.Id, "url", true); err != nil {
		t.Fatal(err)
	}
	dispatcher := ext.NewDispatcher(&ext.DispatcherOpts{MaxRoutines: -1})
	LoadLocks(dispatcher)
	id := int64(300)
	send := func(text string) int {
		t.Helper()
		id++
		msg := trustedLinkMessage(chat, text, "")
		msg.MessageId, msg.Date, msg.From = id, 1, &gotgbot.User{Id: 42, FirstName: "Member"}
		before := len(client.callsFor("deleteMessage"))
		if err := dispatcher.ProcessUpdate(bot, &gotgbot.Update{UpdateId: id, Message: msg}, nil); err != nil {
			t.Fatal(err)
		}
		return len(client.callsFor("deleteMessage")) - before
	}
	if got := send("https://docs.trusted.com/x"); got != 0 {
		t.Fatalf("a trusted link was deleted %d times", got)
	}
	if got := send("https://evil.com"); got != 1 {
		t.Fatalf("an untrusted link was deleted %d times, want 1", got)
	}
	if err := locks.UpdateLock(chat.Id, "previews", true); err != nil {
		t.Fatal(err)
	}
	if got := send("https://trusted.com"); got != 1 {
		t.Fatalf("the previews lock deleted a trusted link %d times, want 1", got)
	}
}

// TestNewcomerTrustedLinks proves the No links rule spares a newcomer's trusted link, while the
// other rules and the AI filter's test of risk stay as they were.
func TestNewcomerTrustedLinks(t *testing.T) {
	env := newNewcomerRuleEnv(t)
	trustLinks(t, env.chat.Id, "trusted.com")
	newcomer := env.member(0)
	link := func(url string, forwarded bool) func(*gotgbot.Message) {
		return func(m *gotgbot.Message) {
			*m = gotgbot.Message{MessageId: m.MessageId, Date: m.Date, Chat: m.Chat, From: m.From,
				Text: url, Entities: []gotgbot.MessageEntity{{Type: "url", Length: int64(len(url))}}}
			if forwarded {
				m.ForwardOrigin = gotgbot.MessageOriginHiddenUser{SenderUserName: "x"}
			}
		}
	}
	env.deliver(env.from(newcomer, link("https://trusted.com/a", false)), false)
	if env.deleted() != 0 {
		t.Fatal("a newcomer's trusted link was deleted")
	}
	env.deliver(env.from(newcomer, link("https://trusted.com.evil.com", false)), false)
	if env.deleted() != 1 {
		t.Fatalf("deleted = %d after an untrusted link, want 1", env.deleted())
	}
	env.deliver(env.from(newcomer, link("https://trusted.com/a", true)), false)
	if env.deleted() != 2 {
		t.Fatalf("deleted = %d after a forwarded trusted link, want 2", env.deleted())
	}
	msg := env.from(newcomer, link("https://trusted.com/a", false))
	if !aispamRisky(&msg) {
		t.Error("a trusted link is no longer risky to the AI filter")
	}
}
