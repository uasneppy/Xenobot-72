//go:build testtools

package modules

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/locks"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
)

func buttonMessage(buttons ...gotgbot.InlineKeyboardButton) *gotgbot.Message {
	return &gotgbot.Message{
		Text:        "hello",
		ReplyMarkup: &gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{buttons}},
	}
}

func TestModerationViewReadsEveryForm(t *testing.T) {
	bold := func(s string) gotgbot.RichText { return gotgbot.RichTextBold{Text: gotgbot.RichTextString(s)} }
	plain := func(s string) gotgbot.RichText { return gotgbot.RichTextString(s) }
	link := gotgbot.RichTextUrl{Text: plain("here"), Url: "https://rich.example"}
	for _, tc := range []struct {
		name string
		msg  *gotgbot.Message
		want string
		link bool // the url lock sees it
	}{
		{"link button", buttonMessage(gotgbot.InlineKeyboardButton{Text: "Play now", Url: "https://casino.example/x"}),
			"hello\nPlay now\nhttps://casino.example/x", true},
		{"web app button", buttonMessage(gotgbot.InlineKeyboardButton{Text: "Open", WebApp: &gotgbot.WebAppInfo{Url: "https://app.example"}}),
			"hello\nOpen\nhttps://app.example", true},
		{"login button", buttonMessage(gotgbot.InlineKeyboardButton{Text: "Log in", LoginUrl: &gotgbot.LoginUrl{Url: "https://login.example"}}),
			"hello\nLog in\nhttps://login.example", true},
		{"callback button", buttonMessage(gotgbot.InlineKeyboardButton{Text: "Vote", CallbackData: "x"}), "hello", false},
		{"rich message", rich(gotgbot.Chat{}, gotgbot.RichBlockParagraph{Text: gotgbot.RichTextArray{bold("cas"), plain("ino "), link}}),
			"casino here\nhttps://rich.example", true},
		{"rich message with no link", rich(gotgbot.Chat{}, gotgbot.RichBlockParagraph{Text: plain("just words")}), "just words", false},
		{"rich parts the library leaves out", rich(gotgbot.Chat{},
			gotgbot.RichBlockExpandableBlockQuotation{Text: plain("folded"), Credit: plain("author")},
			gotgbot.RichBlockTable{Caption: plain("table")},
			gotgbot.RichBlockDocument{Caption: &gotgbot.RichBlockCaption{Text: plain("file"), Credit: plain("by me")}},
			gotgbot.RichBlockParagraph{Text: gotgbot.RichTextButton{Button: gotgbot.RichMessageButton{Text: plain("tap"), Url: "https://b.example"}}},
		), "folded\nauthor\ntable\nfile\nby me\ntap\nhttps://b.example", true},
		{"checklist", &gotgbot.Message{Checklist: &gotgbot.Checklist{Title: "To do", Tasks: []gotgbot.ChecklistTask{
			{Text: "buy milk"}, {Text: "see this", TextEntities: []gotgbot.MessageEntity{{Type: "text_link", Length: 3, Url: "https://list.example"}}},
		}}}, "To do\nbuy milk\nsee this\nhttps://list.example", true},
		{"contact", &gotgbot.Message{Contact: &gotgbot.Contact{
			FirstName: "Cheap", LastName: "Coins", PhoneNumber: "+380501112233",
			Vcard: "BEGIN:VCARD\r\nFN:Cheap\r\nitem1.URL;type=pref:card.example/x\r\nNOTE:write t.me/coins\r\nEND:VCARD",
		}}, "Cheap Coins\n+380501112233\ncard.example/x\nt.me/coins", true},
		{"contact with no link", &gotgbot.Message{Contact: &gotgbot.Contact{FirstName: "Ann", PhoneNumber: "+1"}}, "Ann\n+1", false},
		{"giveaway", &gotgbot.Message{Giveaway: &gotgbot.Giveaway{Chats: []gotgbot.Chat{{Title: "Casino Club"}}, PrizeDescription: "a phone"}},
			"Casino Club\na phone", false},
		{"giveaway winners", &gotgbot.Message{GiveawayWinners: &gotgbot.GiveawayWinners{Chat: gotgbot.Chat{Title: "Casino Club"}, PrizeDescription: "a phone"}},
			"Casino Club\na phone", false},
		{"story", &gotgbot.Message{Story: &gotgbot.Story{Chat: gotgbot.Chat{Title: "Casino Club"}}}, "Casino Club", false},
		{"venue", &gotgbot.Message{Venue: &gotgbot.Venue{Title: "Casino", Address: "Main st"}}, "Casino\nMain st", false},
		{"game", &gotgbot.Message{Game: &gotgbot.Game{Title: "Slots", Description: "play"}}, "Slots\nplay", false},
		{"invoice", &gotgbot.Message{Invoice: &gotgbot.Invoice{Title: "Coins", Description: "cheap"}}, "Coins\ncheap", false},
		{"link preview", &gotgbot.Message{Text: "hello", LinkPreviewOptions: &gotgbot.LinkPreviewOptions{Url: "https://p.example"}},
			"hello\nhttps://p.example", true},
		{"link preview of a written link", &gotgbot.Message{
			Text: "see https://p.example", LinkPreviewOptions: &gotgbot.LinkPreviewOptions{Url: "https://p.example"},
			Entities: []gotgbot.MessageEntity{{Type: "url", Offset: 4, Length: 17}},
		}, "see https://p.example\nhttps://p.example", true},
		{"link preview switched off", &gotgbot.Message{Text: "hello", LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true, Url: "https://p.example"}},
			"hello", false},
		{"poll attachment", &gotgbot.Message{Poll: &gotgbot.Poll{Question: "Where?", Media: &gotgbot.PollMedia{Link: &gotgbot.Link{Url: "https://poll.example"}}}},
			"Where?\nhttps://poll.example", true},

		// A message with none of these reads as it did.
		{"text", &gotgbot.Message{Text: "see a.example now", Entities: []gotgbot.MessageEntity{{Type: "url", Offset: 4, Length: 9}}},
			"see a.example now\na.example", true},
		{"caption", &gotgbot.Message{Caption: "plain", Photo: []gotgbot.PhotoSize{{}}}, "plain", false},
		{"poll", &gotgbot.Message{Poll: &gotgbot.Poll{Question: "Q", Options: []gotgbot.PollOption{{Text: "a"}, {Text: "a"}}}}, "Q\na\na", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.msg.Chat = gotgbot.Chat{Id: -100500, Type: "supergroup"}
			view := moderationViewOf(tc.msg)
			if view.Own != tc.want || view.QuotedExternal != "" {
				t.Errorf("view = %#v, want own %q", view, tc.want)
			}
			if got := lockMap["url"](tc.msg); got != tc.link {
				t.Errorf("url lock = %v, want %v", got, tc.link)
			}
		})
	}
}

// messageFieldsUnread are the content fields of a message with nothing in them to judge as text, and
// why; messageFieldsAside are its other fields: what the message is about, not what it says, and the
// service messages, which only report something done.
var (
	messageFieldsUnread = map[string]string{
		"Animation": "media", "Audio": "media: file names and tags are not read", "Document": "media", "LivePhoto": "media",
		"PaidMedia": "media", "Photo": "media", "Sticker": "media", "Video": "media", "VideoNote": "media", "Voice": "media",
		"Dice": "a random emoji", "Location": "coordinates", "ReplyToMessage": "someone else's message",
		"ReplyToStory": "someone else's story", "EffectId": "an animation",
	}
	messageFieldsAside = strings.Fields(`MessageId MessageThreadId DirectMessagesTopic From SenderChat SenderBoostCount
		SenderBusinessBot SenderTag ReceiverUser EphemeralMessageId Date GuestQueryId BusinessConnectionId Chat ForwardOrigin
		IsTopicMessage IsAutomaticForward ReplyToChecklistTaskId ReplyToPollOptionId ViaBot GuestBotCallerUser GuestBotCallerChat
		EditDate HasProtectedContent IsFromOffline IsPaidPost MediaGroupId AuthorSignature PaidStarCount SuggestedPostInfo
		ShowCaptionAboveMedia HasMediaSpoiler

		NewChatMembers LeftChatMember ChatOwnerLeft ChatOwnerChanged NewChatTitle NewChatPhoto DeleteChatPhoto GroupChatCreated
		SupergroupChatCreated ChannelChatCreated MessageAutoDeleteTimerChanged MigrateToChatId MigrateFromChatId PinnedMessage
		SuccessfulPayment RefundedPayment UsersShared ChatShared Gift UniqueGift GiftUpgradeSent ConnectedWebsite
		WriteAccessAllowed PassportData ProximityAlertTriggered BoostAdded ChatBackgroundSet ChecklistTasksDone ChecklistTasksAdded
		CommunityChatAdded CommunityChatJoined CommunityChatRemoved DirectMessagePriceChanged ForumTopicCreated ForumTopicEdited
		ForumTopicClosed ForumTopicReopened GeneralForumTopicHidden GeneralForumTopicUnhidden GiveawayCreated GiveawayCompleted
		ManagedBotCreated PaidMessagePriceChanged PollOptionAdded PollOptionDeleted SuggestedPostApproved
		SuggestedPostApprovalFailed SuggestedPostDeclined SuggestedPostPaid SuggestedPostRefunded VideoChatScheduled
		VideoChatStarted VideoChatEnded VideoChatParticipantsInvited WebAppData`)
)

// Every field of a message is sorted: read by the shared view (with a sample that proves it), nothing
// to read, or not the member's words. A new field of the library fails here until someone decides.
func TestModerationSortsEveryMessageField(t *testing.T) {
	const word = "casino.example"
	entity := []gotgbot.MessageEntity{{Type: "text_link", Length: 1, Url: "https://" + word}}
	read := map[string]gotgbot.Message{
		"Text":     {Text: word},
		"Entities": {Text: "x", Entities: entity},
		"Caption":  {Caption: word}, "CaptionEntities": {Caption: "x", CaptionEntities: entity},
		"LinkPreviewOptions": {Text: "x", LinkPreviewOptions: &gotgbot.LinkPreviewOptions{Url: "https://" + word}},
		"RichMessage":        *rich(gotgbot.Chat{}, gotgbot.RichBlockParagraph{Text: gotgbot.RichTextString(word)}),
		"Checklist":          {Checklist: &gotgbot.Checklist{Title: word}},
		"Contact":            {Contact: &gotgbot.Contact{FirstName: word}},
		"Game":               {Game: &gotgbot.Game{Title: word}},
		"Poll":               {Poll: &gotgbot.Poll{Question: word}},
		"Venue":              {Venue: &gotgbot.Venue{Address: word}},
		"Story":              {Story: &gotgbot.Story{Chat: gotgbot.Chat{Title: word}}},
		"Invoice":            {Invoice: &gotgbot.Invoice{Description: word}},
		"Giveaway":           {Giveaway: &gotgbot.Giveaway{PrizeDescription: word}},
		"GiveawayWinners":    {GiveawayWinners: &gotgbot.GiveawayWinners{PrizeDescription: word}},
		"ReplyMarkup":        *buttonMessage(gotgbot.InlineKeyboardButton{Text: "x", Url: "https://" + word}),
		"ExternalReply":      {ExternalReply: externalChannelReply(word)},
		"Quote":              {Quote: &gotgbot.TextQuote{Text: word}, ExternalReply: externalChannelReply("x")},
	}
	for name, msg := range read {
		if !strings.Contains(moderationViewOf(&msg).MatchText(), word) {
			t.Errorf("%s is listed as read, but the view does not hold it", name)
		}
	}
	fields := reflect.TypeFor[gotgbot.Message]()
	sorted := 0
	for i := range fields.NumField() {
		field := fields.Field(i)
		if !field.IsExported() {
			continue
		}
		_, isRead := read[field.Name]
		_, unread := messageFieldsUnread[field.Name]
		lists := 0
		for _, in := range []bool{isRead, unread, slices.Contains(messageFieldsAside, field.Name)} {
			if in {
				lists++
			}
		}
		if lists != 1 {
			t.Errorf("Message.%s is in %d of the three lists, want exactly one: decide whether the filters read it", field.Name, lists)
		}
		sorted++
	}
	if known := len(read) + len(messageFieldsUnread) + len(messageFieldsAside); known != sorted {
		t.Errorf("the lists name %d fields, the message has %d", known, sorted)
	}
}

// The url and messages locks delete the forms they could not see, through the dispatcher.
func TestLocksReadEveryForm(t *testing.T) {
	client := newModuleBotClient()
	bot := newModuleTestBot(client)
	dispatcher := ext.NewDispatcher(&ext.DispatcherOpts{MaxRoutines: -1})
	LoadLocks(dispatcher)
	sender := &gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Member"}
	richText := rich(gotgbot.Chat{}, gotgbot.RichBlockParagraph{Text: gotgbot.RichTextString("words")})
	list := &gotgbot.Message{Checklist: &gotgbot.Checklist{Title: "words"}}
	button := buttonMessage(gotgbot.InlineKeyboardButton{Text: "go", Url: "https://x.example"})
	for i, tc := range []struct {
		lock    string
		msg     *gotgbot.Message
		deleted bool
	}{
		{"url", button, true},
		{"url", richText, false},
		{"previews", button, false},
		{"messages", richText, true},
		{"messages", list, true},
		{"media", richText, false},
		{"forward", button, false},
	} {
		chat := gotgbot.Chat{Id: uniqueModuleChatID(), Type: "supergroup", Title: "Locks"}
		if err := locks.UpdateLock(chat.Id, tc.lock, true); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.DB.Where("chat_id = ?", chat.Id).Delete(&models.LockSettings{}) })
		msg := *tc.msg
		msg.MessageId, msg.Date, msg.Chat, msg.From = int64(500+i), 1, chat, sender
		before := len(client.callsFor("deleteMessage"))
		if err := dispatcher.ProcessUpdate(bot, &gotgbot.Update{UpdateId: msg.MessageId, Message: &msg}, nil); err != nil {
			t.Fatal(err)
		}
		got := client.callsFor("deleteMessage")[before:]
		if (len(got) == 1) != tc.deleted {
			t.Errorf("lock %s, message %d: deletes = %d, want deleted %v", tc.lock, i, len(got), tc.deleted)
		}
		if tc.deleted && len(got) == 1 && fmt.Sprint(got[0].Params["message_id"]) != fmt.Sprint(msg.MessageId) {
			t.Errorf("deleted %v, want %d", got[0].Params["message_id"], msg.MessageId)
		}
	}
}

// TestAISpamReadsEveryForm reads the request the TypeSafe stand-in receives for the forms the filter
// used to miss.
func TestAISpamReadsEveryForm(t *testing.T) {
	defer raidPosts.wait()
	e := newCorrectEnv(t)
	var body struct {
		State struct {
			Message struct {
				Text        string   `json:"text"`
				LinkDomains []string `json:"link_domains"`
			} `json:"message"`
		} `json:"state"`
	}
	withAISpamJevServer(t, func(w http.ResponseWriter, r *http.Request) {
		e.asked.Add(1)
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		_, _ = fmt.Fprint(w, aispamDecisionBody(0.1, "none"))
	})
	richLink := gotgbot.RichTextUrl{Text: gotgbot.RichTextString("here"), Url: "https://rich.example/a"}
	for _, tc := range []struct {
		name, text string
		msg        *gotgbot.Message
		domains    []string
	}{
		{"button", "hello", buttonMessage(gotgbot.InlineKeyboardButton{Text: "Play", Url: "https://casino.example/x"}), []string{"casino.example"}},
		{"rich message", "earn here", rich(e.chat, gotgbot.RichBlockParagraph{Text: gotgbot.RichTextArray{gotgbot.RichTextString("earn "), richLink}}),
			[]string{"rich.example"}},
		{"checklist", "To do\nsee t.me/coins", &gotgbot.Message{Checklist: &gotgbot.Checklist{Title: "To do", Tasks: []gotgbot.ChecklistTask{{Text: "see t.me/coins"}}}},
			[]string{"t.me"}},
	} {
		msg := *tc.msg
		msg.From = &e.member
		before := e.asked.Load()
		body.State.Message.LinkDomains = nil
		e.post(t, msg, false)
		if e.asked.Load() != before+1 {
			t.Errorf("%s: provider calls = %d, want 1", tc.name, e.asked.Load()-before)
			continue
		}
		if got := body.State.Message; got.Text != tc.text || !slices.Equal(got.LinkDomains, tc.domains) {
			t.Errorf("%s: sent %+v, want text %q and domains %v", tc.name, got, tc.text, tc.domains)
		}
	}
}

// The repeat rule and /spam recognise a text by the whole message: the same words under another
// button are another text, and the same button under the same words is a copy.
func TestSpamFingerprintReadsButtons(t *testing.T) {
	of := func(url string) string {
		msg := buttonMessage(gotgbot.InlineKeyboardButton{Text: "Open the menu now", Url: url})
		return spamFingerprint(moderationViewOf(msg))
	}
	first, copied, other := of("https://a.example/x"), of("https://a.example/x"), of("https://b.example/x")
	if first == "" || first != copied || first == other {
		t.Errorf("fingerprints = %q, %q for a copy and %q for another button", first, copied, other)
	}
	if !spamRemembers(&gotgbot.Message{Checklist: &gotgbot.Checklist{Title: "ad"}}) ||
		!spamRemembers(&gotgbot.Message{Photo: []gotgbot.PhotoSize{{}}, ReplyMarkup: buttonMessage(gotgbot.InlineKeyboardButton{Text: "x", Url: "https://x.example"}).ReplyMarkup}) {
		t.Error("/spam does not remember a checklist, or a picture with a link button")
	}
}

// TestLocksSortEveryContentField: whatever a member can post is a message to the messages and comments
// locks, so a new content field of the library fails here until the locks know it.
func TestLocksSortEveryContentField(t *testing.T) {
	// What accompanies a message that has content of its own.
	attributes := []string{
		"Entities", "Caption", "CaptionEntities", "LinkPreviewOptions", "ReplyMarkup", "ExternalReply", "Quote",
		"ReplyToMessage", "ReplyToStory", "EffectId",
	}
	fields := reflect.TypeFor[gotgbot.Message]()
	for i := range fields.NumField() {
		name := fields.Field(i).Name
		if slices.Contains(messageFieldsAside, name) || slices.Contains(attributes, name) {
			continue
		}
		var msg gotgbot.Message
		switch field := reflect.ValueOf(&msg).Elem().Field(i); field.Kind() {
		case reflect.Pointer:
			field.Set(reflect.New(field.Type().Elem()))
		case reflect.Slice:
			field.Set(reflect.MakeSlice(field.Type(), 1, 1))
		case reflect.String:
			field.SetString("x")
		default:
			t.Fatalf("Message.%s: unexpected kind %s", name, field.Kind())
		}
		for _, lock := range []string{"messages", "comments"} {
			if !restrMap[lock](&msg) {
				t.Errorf("the %s lock lets Message.%s through", lock, name)
			}
		}
	}
	story := &gotgbot.Message{Story: &gotgbot.Story{}}
	if !restrMap["media"](story) || !restrMap["media"](&gotgbot.Message{PaidMedia: &gotgbot.PaidMediaInfo{}}) ||
		!lockMap["forward"](story) {
		t.Error("a shared story or paid media passes the media or forward lock")
	}
	if restrMap["messages"](&gotgbot.Message{NewChatTitle: "x"}) {
		t.Error("the messages lock takes a service message")
	}
}

// TestRTLLockReadsEveryForm: the rtl lock reads captions and polls like text, in every such script.
func TestRTLLockReadsEveryForm(t *testing.T) {
	rtl := lockMap["rtl"]
	for name, msg := range map[string]gotgbot.Message{
		"Arabic":             {Text: "hi \u0645\u0631\u062d\u0628\u0627"},
		"presentation forms": {Text: "\ufee3\ufeae"},
		"Hebrew":             {Text: "\u05e9\u05dc\u05d5\u05dd"},
		"Syriac":             {Text: "\u072b\u0720"},
		"Thaana":             {Text: "\u0780\u0787"},
		"N'Ko":               {Text: "\u07ca\u07cb"},
		"caption":            {Caption: "\u0645\u0631\u062d\u0628\u0627", Photo: []gotgbot.PhotoSize{{}}},
		"poll":               {Poll: &gotgbot.Poll{Question: "\u0645\u0631\u062d\u0628\u0627"}},
		"checklist":          {Checklist: &gotgbot.Checklist{Title: "\u0645\u0631\u062d\u0628\u0627"}},
	} {
		if !rtl(&msg) {
			t.Errorf("%s passes the rtl lock", name)
		}
	}
	for _, text := range []string{"hello", "привіт", "नमस्ते", "你好 🙂"} {
		if rtl(&gotgbot.Message{Text: text, Caption: text}) {
			t.Errorf("%q is held by the rtl lock", text)
		}
	}
}
