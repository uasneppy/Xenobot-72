//go:build testtools

package modules

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/message"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/uasneppy/Xenobot-72/xenobot/db"
	"github.com/uasneppy/Xenobot-72/xenobot/db/approvals"
	dbcache "github.com/uasneppy/Xenobot-72/xenobot/db/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/db/deletion"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/logchannels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/newcomers"
	"github.com/uasneppy/Xenobot-72/xenobot/db/user"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
)

func TestNewcomerRuleHit(t *testing.T) {
	all := newcomers.Settings{NoLinks: true, NoForwards: true, NoMedia: true, NoMentions: true}
	chat := gotgbot.Chat{Id: -100500, Type: "supergroup"}
	entity := func(kind, text string) *gotgbot.Message {
		return &gotgbot.Message{Chat: chat, Text: text, Entities: []gotgbot.MessageEntity{{Type: kind, Length: int64(len(text))}}}
	}
	outsider := func(name string, u *gotgbot.User) bool { return name == "stranger" || (u != nil && u.Id == 7) }
	cases := []struct {
		name string
		msg  *gotgbot.Message
		s    newcomers.Settings
		want string
	}{
		{"plain", &gotgbot.Message{Chat: chat, Text: "hello there. e.g. this"}, all, ""},
		{"url entity", entity("url", "spam.example"), all, newcomerKindLinks},
		{"text link", &gotgbot.Message{Chat: chat, Text: "here", Entities: []gotgbot.MessageEntity{{Type: "text_link", Length: 4, Url: "https://x.example"}}}, all, newcomerKindLinks},
		{"written t.me", &gotgbot.Message{Chat: chat, Text: "join t.me/abc"}, all, newcomerKindLinks},
		{"caption link", &gotgbot.Message{Chat: chat, Caption: "see https://x.example"}, all, newcomerKindLinks},
		{"url button", &gotgbot.Message{Chat: chat, Text: "x", ReplyMarkup: &gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{{{Text: "go", Url: "https://x.example"}}}}}, all, newcomerKindLinks},
		{"forward", &gotgbot.Message{Chat: chat, Text: "x", ForwardOrigin: gotgbot.MessageOriginHiddenUser{}}, all, newcomerKindForwards},
		{"external quote", &gotgbot.Message{Chat: chat, Text: "x", ExternalReply: &gotgbot.ExternalReplyInfo{Chat: &gotgbot.Chat{Id: -100900}}}, all, newcomerKindForwards},
		{"reply across topics", &gotgbot.Message{Chat: chat, Text: "x", ExternalReply: &gotgbot.ExternalReplyInfo{Chat: &chat}}, all, ""},
		{"photo", &gotgbot.Message{Chat: chat, Photo: []gotgbot.PhotoSize{{}}}, all, newcomerKindMedia},
		{"video", &gotgbot.Message{Chat: chat, Video: &gotgbot.Video{}}, all, newcomerKindMedia},
		{"animation", &gotgbot.Message{Chat: chat, Animation: &gotgbot.Animation{}}, all, newcomerKindMedia},
		{"document", &gotgbot.Message{Chat: chat, Document: &gotgbot.Document{}}, all, newcomerKindMedia},
		{"audio", &gotgbot.Message{Chat: chat, Audio: &gotgbot.Audio{}}, all, newcomerKindMedia},
		{"voice", &gotgbot.Message{Chat: chat, Voice: &gotgbot.Voice{}}, all, newcomerKindMedia},
		{"video note", &gotgbot.Message{Chat: chat, VideoNote: &gotgbot.VideoNote{}}, all, newcomerKindMedia},
		{"sticker", &gotgbot.Message{Chat: chat, Sticker: &gotgbot.Sticker{}}, all, newcomerKindMedia},
		{"outsider", entity("mention", "@stranger"), all, newcomerKindMentions},
		{"insider", entity("mention", "@friend"), all, ""},
		{"text mention", &gotgbot.Message{Chat: chat, Text: "x", Entities: []gotgbot.MessageEntity{{Type: "text_mention", Length: 1, User: &gotgbot.User{Id: 7}}}}, all, newcomerKindMentions},
		{"links off", entity("url", "spam.example"), newcomers.Settings{NoForwards: true, NoMedia: true, NoMentions: true}, ""},
		{"story", &gotgbot.Message{Chat: chat, Story: &gotgbot.Story{}}, all, newcomerKindForwards},
		{"paid media", &gotgbot.Message{Chat: chat, PaidMedia: &gotgbot.PaidMediaInfo{}}, all, newcomerKindMedia},
		{"live photo", &gotgbot.Message{Chat: chat, LivePhoto: &gotgbot.LivePhoto{}}, all, newcomerKindMedia},
		{"link preview", &gotgbot.Message{Chat: chat, Text: "x", LinkPreviewOptions: &gotgbot.LinkPreviewOptions{Url: "https://x.example"}}, all, newcomerKindLinks},
		{"preview off", &gotgbot.Message{Chat: chat, Text: "x", LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true}}, all, ""},
		{"poll media", &gotgbot.Message{Chat: chat, Poll: &gotgbot.Poll{Media: &gotgbot.PollMedia{Video: &gotgbot.Video{}}}}, all, newcomerKindMedia},
		{"poll option media", &gotgbot.Message{Chat: chat, Poll: &gotgbot.Poll{Options: []gotgbot.PollOption{{Media: &gotgbot.PollMedia{Sticker: &gotgbot.Sticker{}}}}}}, all, newcomerKindMedia},
		{"poll link", &gotgbot.Message{Chat: chat, Poll: &gotgbot.Poll{Media: &gotgbot.PollMedia{Link: &gotgbot.Link{Url: "https://x.example"}}}}, all, newcomerKindLinks},
		{"poll option link", &gotgbot.Message{Chat: chat, Poll: &gotgbot.Poll{Options: []gotgbot.PollOption{{Text: "go", TextEntities: []gotgbot.MessageEntity{{Type: "text_link", Length: 2, Url: "https://x.example"}}}}}}, all, newcomerKindLinks},
		{"checklist link", &gotgbot.Message{Chat: chat, Checklist: &gotgbot.Checklist{Title: "t", Tasks: []gotgbot.ChecklistTask{{Text: "see t.me/abc"}}}}, all, newcomerKindLinks},
		{"checklist mention", &gotgbot.Message{Chat: chat, Checklist: &gotgbot.Checklist{Title: "@stranger", TitleEntities: []gotgbot.MessageEntity{{Type: "mention", Length: 9}}}}, all, newcomerKindMentions},
		{"rich link", rich(chat, gotgbot.RichBlockParagraph{Text: gotgbot.RichTextUrl{Text: gotgbot.RichTextString("x"), Url: "https://x.example"}}), all, newcomerKindLinks},
		{"rich photo", rich(chat, gotgbot.RichBlockCollage{Blocks: gotgbot.RichBlockArray{gotgbot.RichBlockPhoto{}}}), all, newcomerKindMedia},
		{"rich mention", rich(chat, gotgbot.RichBlockParagraph{Text: gotgbot.RichTextArray{gotgbot.RichTextMention{Text: gotgbot.RichTextString("@stranger"), Username: "stranger"}}}), all, newcomerKindMentions},
		{"rich text mention", rich(chat, gotgbot.RichBlockParagraph{Text: gotgbot.RichTextTextMention{Text: gotgbot.RichTextString("x"), User: gotgbot.User{Id: 7}}}), all, newcomerKindMentions},
		{"rich plain", rich(chat, gotgbot.RichBlockParagraph{Text: gotgbot.RichTextString("hello")}), all, ""},
		{"external quote link", &gotgbot.Message{
			Chat: chat, Text: "look", ExternalReply: &gotgbot.ExternalReplyInfo{Chat: &gotgbot.Chat{Id: -100900}},
			Quote: &gotgbot.TextQuote{Text: "spam.example", Entities: []gotgbot.MessageEntity{{Type: "url", Length: 12}}},
		}, newcomers.Settings{NoLinks: true}, newcomerKindLinks},
		{"own quote link", &gotgbot.Message{
			Chat: chat, Text: "look", Quote: &gotgbot.TextQuote{Text: "https://x.example"},
		}, newcomers.Settings{NoLinks: true}, ""},
		{"outsider contact", &gotgbot.Message{Chat: chat, Contact: &gotgbot.Contact{UserId: 7}}, all, newcomerKindMentions},
		{"contact without an ID", &gotgbot.Message{Chat: chat, Contact: &gotgbot.Contact{}}, all, newcomerKindMentions},
		{"insider contact", &gotgbot.Message{Chat: chat, Contact: &gotgbot.Contact{UserId: 8}}, all, ""},
		{"contact, mentions off", &gotgbot.Message{Chat: chat, Contact: &gotgbot.Contact{}}, newcomers.Settings{NoLinks: true}, ""},
		{"all off", &gotgbot.Message{Chat: chat, Photo: []gotgbot.PhotoSize{{}}, Caption: "t.me/a"}, newcomers.Settings{}, ""},
	}
	for _, c := range cases {
		if got := newcomerRuleHit(c.msg, moderationViewOf(c.msg), c.s, outsider, func() bool { return false }); got != c.want {
			t.Errorf("%s: hit = %q, want %q", c.name, got, c.want)
		}
	}
}

func rich(chat gotgbot.Chat, blocks ...gotgbot.RichBlock) *gotgbot.Message {
	return &gotgbot.Message{Chat: chat, RichMessage: &gotgbot.RichMessage{Blocks: blocks}}
}

// newcomerRuleClient answers the member lookups the rule makes; the embedded client records all calls.
type newcomerRuleClient struct {
	*moduleBotClient
	env *newcomerRuleEnv
}

func (c newcomerRuleClient) RequestWithContext(ctx context.Context, token, method string, params map[string]any, opts *gotgbot.RequestOpts) (json.RawMessage, error) {
	response, err := c.moduleBotClient.RequestWithContext(ctx, token, method, params, opts)
	if err != nil {
		return response, err
	}
	if method == "deleteMessages" && c.env.onDelete != nil {
		c.env.onDelete()
	}
	id := fmt.Sprint(params["user_id"])
	if method == "sendMessage" && c.env.hungChat != 0 && fmt.Sprint(params["chat_id"]) == strconv.FormatInt(c.env.hungChat, 10) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if user, ok := params["user_id"].(int64); ok && method == "getChatMember" && c.env.members[user] != "" {
		return json.RawMessage(c.env.members[user]), nil
	}
	switch {
	case method == "getChatMember" && id == "999":
		return json.RawMessage(fmt.Sprintf(`{"status":"administrator","can_delete_messages":%t,"can_restrict_members":%t,"user":{"id":999,"is_bot":true,"first_name":"Bot"}}`, c.env.canDelete, !c.env.noRestrict)), nil
	case method == "getChatMember" && id == strconv.FormatInt(c.env.admin.Id, 10):
		return json.Marshal(map[string]any{"status": "administrator", "user": c.env.admin})
	case method == "getChatAdministrators":
		return json.Marshal([]map[string]any{{"status": "administrator", "user": c.env.admin}})
	case method == "getChat" && fmt.Sprint(params["chat_id"]) == strconv.FormatInt(c.env.chat.Id, 10):
		return json.Marshal(map[string]any{"id": c.env.chat.Id, "type": "supergroup", "linked_chat_id": c.env.linked.Id,
			"permissions": map[string]any{
				"can_send_messages": true, "can_send_photos": true,
				"can_react_to_messages": true, "can_edit_tag": true, "can_manage_topics": true,
			}})
	case method == "getChat" && fmt.Sprint(params["chat_id"]) == strconv.FormatInt(c.env.linked.Id, 10):
		return json.Marshal(c.env.linked)
	}
	return response, err
}

type newcomerRuleEnv struct {
	*newcomerEnv
	dispatcher *ext.Dispatcher
	admin      gotgbot.User
	linked     gotgbot.Chat
	canDelete  bool
	noRestrict bool
	hungChat   int64            // sends to it wait for their context to end
	onDelete   func()           // runs inside deleteMessages
	members    map[int64]string // getChatMember answers by user
}

func newNewcomerRuleEnv(t *testing.T) *newcomerRuleEnv {
	t.Helper()
	withRealLocales(t)
	env := &newcomerRuleEnv{
		newcomerEnv: newNewcomerEnv(t), dispatcher: ext.NewDispatcher(&ext.DispatcherOpts{}), canDelete: true,
		admin:  gotgbot.User{Id: uniqueLinkOwnerID(), FirstName: "Admin", Username: "theadmin"},
		linked: gotgbot.Chat{Id: uniqueModuleChatID(), Type: "channel", Username: "linkednews"},
	}
	env.chat.Username = "thisgroup"
	env.bot.BotClient = newcomerRuleClient{moduleBotClient: env.client, env: env}
	env.client.responses["sendMessage"] = json.RawMessage(fmt.Sprintf(
		`{"message_id":9001,"date":%d,"chat":{"id":%d,"type":"supergroup","title":"Newcomers"}}`, time.Now().Unix(), env.chat.Id))
	LoadBlacklists(env.dispatcher)
	manualRecordsCleanup(t, env.chat.Id)
	deletionCleanup(t, env.chat.Id)
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", env.chat.Id).Delete(&models.ApprovedUsers{})
		cache.InvalidateAdminCache(env.chat.Id)
	})
	if _, err := newcomers.Set(context.Background(), env.chat.Id, 1, func(s *newcomers.Settings) {
		s.NoLinks, s.NoForwards, s.NoMedia, s.NoMentions = true, true, true, true
	}); err != nil {
		t.Fatal(err)
	}
	return env
}

func (e *newcomerRuleEnv) from(userID int64, set func(*gotgbot.Message)) gotgbot.Message {
	e.msgID++
	msg := gotgbot.Message{
		MessageId: e.msgID, Date: time.Now().Unix(), Chat: e.chat,
		From: &gotgbot.User{Id: userID, FirstName: "New<b>"},
	}
	set(&msg)
	return msg
}

func (e *newcomerRuleEnv) deliver(msg gotgbot.Message, edited bool) {
	e.t.Helper()
	update := &gotgbot.Update{UpdateId: msg.MessageId, Message: &msg}
	if edited {
		msg.EditDate = time.Now().Unix()
		update = &gotgbot.Update{UpdateId: msg.MessageId + 100000, EditedMessage: &msg}
	}
	if err := e.dispatcher.ProcessUpdate(e.bot, update, nil); err != nil {
		e.t.Fatalf("ProcessUpdate: %v", err)
	}
}

func (e *newcomerRuleEnv) deleted() int {
	n := len(e.client.callsFor("deleteMessage"))
	for _, call := range e.client.callsFor("deleteMessages") {
		n += len(call.Params["message_ids"].([]int64))
	}
	return n
}

func (e *newcomerRuleEnv) records() []models.ChatModRecord {
	e.t.Helper()
	var rows []models.ChatModRecord
	if err := db.DB.Where("chat_id = ?", e.chat.Id).Find(&rows).Error; err != nil {
		e.t.Fatal(err)
	}
	return rows
}

// seen records the members the bot has seen in the group. UpdateChat's append needs PostgreSQL.
func (e *newcomerRuleEnv) seen(userIDs ...int64) {
	e.t.Helper()
	row := models.Chat{ChatId: e.chat.Id}
	err := db.DB.Where("chat_id = ?", e.chat.Id).Assign(models.Chat{Users: userIDs}).FirstOrCreate(&row).Error
	if err != nil {
		e.t.Fatal(err)
	}
	dbcache.DeleteCache(dbcache.CacheKey("chat_users", e.chat.Id))
}

// notices are the messages sent to the group itself.
func (e *newcomerRuleEnv) notices() []string {
	var texts []string
	for _, call := range e.client.callsFor("sendMessage") {
		if fmt.Sprint(call.Params["chat_id"]) == strconv.FormatInt(e.chat.Id, 10) {
			texts = append(texts, fmt.Sprint(call.Params["text"]))
		}
	}
	return texts
}

func (e *newcomerRuleEnv) noPunishment() {
	e.t.Helper()
	for _, method := range []string{"restrictChatMember", "banChatMember", "unbanChatMember"} {
		if n := len(e.client.callsFor(method)); n != 0 {
			e.t.Errorf("%s called %d times", method, n)
		}
	}
}

func linkMessage(msg *gotgbot.Message) { msg.Text = "see https://spam.example" }

func TestNewcomerRuleDeletes(t *testing.T) {
	env := newNewcomerRuleEnv(t)
	mreqSwap(t, &modRedisClient, func() *redis.Client { return nil })
	if err := deletion.SetRule(t.Context(), env.chat.Id, deletion.KindBotAuto, 600); err != nil {
		t.Fatal(err)
	}
	channel := uniqueModuleChatID()
	if err := logchannels.Set(env.chat.Id, env.chat.Title, channel); err != nil {
		t.Fatal(err)
	}
	trusted := env.member(25 * time.Hour)
	db.DB.Model(&models.ChatNewcomer{}).Where("chat_id = ? AND user_id = ?", env.chat.Id, trusted).Update("trusted_at", time.Now())
	stranger := uniqueLinkOwnerID() // no row
	newcomer := env.member(0)

	kinds := map[string]func(*gotgbot.Message){
		"links": linkMessage,
		"forwards": func(m *gotgbot.Message) {
			m.Text, m.ForwardOrigin = "fwd", gotgbot.MessageOriginHiddenUser{SenderUserName: "x"}
		},
		"media": func(m *gotgbot.Message) { m.Sticker = &gotgbot.Sticker{FileId: "s"} },
		"mentions": func(m *gotgbot.Message) {
			m.Text, m.Entities = "@nobody_known", []gotgbot.MessageEntity{{Type: "mention", Length: 13}}
		},
	}
	env.seen(newcomer)
	for name, set := range kinds {
		before := env.deleted()
		env.deliver(env.from(trusted, set), false)
		env.deliver(env.from(stranger, set), false)
		if got := env.deleted(); got != before {
			t.Fatalf("%s: a trusted member or one without a row lost a message", name)
		}
		env.deliver(env.from(newcomer, set), false)
		if got := env.deleted(); got != before+1 {
			t.Fatalf("%s: deleted = %d, want %d", name, got-before, 1)
		}
	}
	records := env.records()
	if len(records) != len(kinds) {
		t.Fatalf("records = %d, want %d", len(records), len(kinds))
	}
	r := records[0]
	if r.Action != modrecords.ActionDelete || r.Source != modrecords.SourceNewcomer ||
		r.ActorKind != modrecords.ActorRule || r.TargetID != newcomer {
		t.Fatalf("record = %+v", r)
	}
	notices := env.notices()
	if len(notices) != 1 || !strings.Contains(notices[0], "New&lt;b&gt;") {
		t.Fatalf("notices = %q", notices)
	}
	env.noPunishment()
	var rows []models.ScheduledDeletion
	db.DB.Where("chat_id = ?", env.chat.Id).Find(&rows)
	if len(rows) != 1 || rows[0].Kind != deletion.KindBotAuto {
		t.Fatalf("queued = %+v", rows)
	}

	// The rule's name is in the log, /history and /why.
	tr := i18n.MustNewTranslator("en")
	const rule = "new member limits"
	inLog, _ := i18n.MustNewTranslator(lang.GetLanguage(&ext.Context{EffectiveChat: &env.chat})).GetString("modlog_rule_newcomer")
	logged := false
	for _, call := range env.client.callsFor("sendMessage") {
		if fmt.Sprint(call.Params["chat_id"]) == strconv.FormatInt(channel, 10) {
			logged = logged || inLog != "" && strings.Contains(fmt.Sprint(call.Params["text"]), inLog)
		}
	}
	if !logged {
		t.Errorf("the log channel was not told the rule %q", inLog)
	}
	entry := historyEntry(tr, historyPage{loc: time.UTC}, modrecords.Record{Source: r.Source, Action: r.Action})
	if !strings.Contains(entry, rule) {
		t.Errorf("/history = %q", entry)
	}
	why, err := whyRead(context.Background(), newcomer)
	if err != nil {
		t.Fatal(err)
	}
	if text, _ := whyRender(tr, why); !strings.Contains(text, rule) {
		t.Errorf("/why = %q", text)
	}

	// An edit that adds a link is deleted, even when the earlier view was fine.
	other := env.member(0)
	msg := env.from(other, func(m *gotgbot.Message) { m.Text = "hello" })
	before := env.deleted()
	env.deliver(msg, false)
	msg.Text = "hello t.me/spam"
	env.deliver(msg, true)
	if env.deleted() != before+1 || len(env.records()) != len(kinds)+1 {
		t.Fatalf("an edit: deleted %d, records %d", env.deleted()-before, len(env.records()))
	}

	// What the rule removes is marked, so the message log and the room memory never see it.
	removed := env.from(other, linkMessage)
	ctx := ext.NewContext(env.bot, &gotgbot.Update{UpdateId: 1, Message: &removed}, nil)
	_ = moduleStruct{}.newcomerWatcher(env.bot, ctx)
	if !updateRemovedByModeration(ctx) {
		t.Error("a removed message was not marked")
	}

	// A command the bot handles is left alone, even with a link; an unknown one is not.
	LoadReports(env.dispatcher)
	before = env.deleted()
	env.deliver(env.from(other, func(m *gotgbot.Message) {
		m.Text = "/report https://spam.example"
		m.Entities = []gotgbot.MessageEntity{{Type: "bot_command", Length: 7}}
	}), false)
	if env.deleted() != before {
		t.Fatal("a handled command was deleted")
	}
	env.deliver(env.from(other, func(m *gotgbot.Message) {
		m.Text = "/nosuch https://spam.example"
		m.Entities = []gotgbot.MessageEntity{{Type: "bot_command", Length: 7}}
	}), false)
	if env.deleted() != before+1 {
		t.Fatal("an unhandled command with a link was kept")
	}
}

func TestNewcomerRuleSpares(t *testing.T) {
	env := newNewcomerRuleEnv(t)
	newcomer := env.member(0)
	spared := func(name string, msg gotgbot.Message) {
		t.Helper()
		env.deliver(msg, false)
		if env.deleted() != 0 {
			t.Fatalf("%s: a message was deleted", name)
		}
	}

	admin := env.admin.Id
	if err := newcomers.Joined(context.Background(), env.chat.Id, admin, time.Now()); err != nil {
		t.Fatal(err)
	}
	spared("admin", env.from(admin, linkMessage))

	approved := env.member(0)
	if err := approvals.AddApprovedUser(env.chat.Id, approved, 1, "test"); err != nil {
		t.Fatal(err)
	}
	spared("approved", env.from(approved, linkMessage))

	// A message another rule already acted on is left to it, by this rule and by the AI filter alike.
	handled := env.from(newcomer, linkMessage)
	ctx := ext.NewContext(env.bot, &gotgbot.Update{UpdateId: 1, Message: &handled}, nil)
	if !newcomerWillRemove(env.bot, ctx) {
		t.Fatal("a newcomer's link is not to be removed")
	}
	for name, mark := range map[string]func(*ext.Context){"forward blocklist": markUpdateUnclean, "removed": markUpdateModerated} {
		ctx := ext.NewContext(env.bot, &gotgbot.Update{UpdateId: 1, Message: &handled}, nil)
		mark(ctx)
		if newcomerWillRemove(env.bot, ctx) {
			t.Errorf("%s: the AI filter would skip a message the rule leaves", name)
		}
	}

	spared("linked channel", env.from(newcomer, func(m *gotgbot.Message) {
		linkMessage(m)
		m.SenderChat, m.IsAutomaticForward = &env.linked, true
	}))
	spared("anonymous admin", env.from(newcomer, func(m *gotgbot.Message) {
		linkMessage(m)
		m.SenderChat = &env.chat
	}))
	spared("bot", env.from(newcomer, func(m *gotgbot.Message) {
		linkMessage(m)
		m.From.IsBot = true
	}))

	t.Run("approvals unreadable", func(t *testing.T) {
		mreqSwap(t, &memberDeletionApprovedLookup, func(context.Context, int64, int64) (bool, error) { return false, errors.New("down") })
		spared("approvals", env.from(newcomer, linkMessage))
	})
	t.Run("row unreadable", func(t *testing.T) {
		mreqSwap(t, &newcomerStateLookup, func(context.Context, int64, int64) (bool, bool, error) { return false, false, errors.New("down") })
		spared("row", env.from(newcomer, linkMessage))
	})
	t.Run("staff group", func(t *testing.T) {
		mreqSwap(t, &presenceStaffLookup, func(int64) *models.StaffGroup { return &models.StaffGroup{} })
		spared("staff group", env.from(newcomer, linkMessage))
	})
	t.Run("no row read without a hit", func(t *testing.T) {
		mreqSwap(t, &newcomerStateLookup, func(context.Context, int64, int64) (bool, bool, error) {
			t.Error("the row was read")
			return false, false, nil
		})
		spared("plain", env.from(newcomer, func(m *gotgbot.Message) { m.Text = "hello" }))
		if _, err := newcomers.Set(context.Background(), env.chat.Id, 1, func(s *newcomers.Settings) { *s = newcomers.Settings{AIOnlyRisky: true} }); err != nil {
			t.Fatal(err)
		}
		spared("four rules off", env.from(newcomer, linkMessage))
	})
}

func TestNewcomerRuleNoDeleteRight(t *testing.T) {
	env := newNewcomerRuleEnv(t)
	env.canDelete = false
	user := env.member(0)
	msg := env.from(user, linkMessage)
	env.deliver(msg, false)
	if env.deleted() != 0 || len(env.records()) != 0 || len(env.notices()) != 0 {
		t.Fatalf("without the delete right: %d deleted, %d records, %q", env.deleted(), len(env.records()), env.notices())
	}
	// A message that broke a rule never counts, deleted or not.
	ctx := ext.NewContext(env.bot, &gotgbot.Update{UpdateId: 1, Message: &msg}, nil)
	_ = moduleStruct{}.newcomerWatcher(env.bot, ctx)
	env.see(ctx)
	if got := env.clean(user); got != 0 {
		t.Fatalf("clean = %d, want 0", got)
	}
}

func TestNewcomerRuleAlbum(t *testing.T) {
	env := newNewcomerRuleEnv(t)
	server := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	mreqSwap(t, &modRedisClient, func() *redis.Client { return rdb })
	env.dispatcher.AddHandlerToGroup(handlers.NewMessage(message.All, lockdownModule.albumCollector), raidFloodGroup)
	if _, err := newcomers.Set(context.Background(), env.chat.Id, 1, func(s *newcomers.Settings) { s.NoMedia = false }); err != nil {
		t.Fatal(err)
	}
	user := env.member(0)
	var msgs []gotgbot.Message
	for _, caption := range []string{"", "t.me/spam", "", "t.me/again"} {
		msg := env.from(user, func(m *gotgbot.Message) {
			m.MediaGroupId, m.Caption, m.Photo = "newc-album", caption, []gotgbot.PhotoSize{{FileId: "p"}}
		})
		msgs = append(msgs, msg)
		env.deliver(msg, false)
	}
	env.deliver(msgs[1], false) // a redelivery
	// Two items with the album call, the two that came after it one by one.
	if got := env.deleted(); got != 4 || len(env.records()) != 1 || len(env.notices()) != 1 {
		t.Fatalf("album: deleted %d, records %d, notices %d", got, len(env.records()), len(env.notices()))
	}
}

func TestNewcomerNoticeOncePerMember(t *testing.T) {
	server := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	for name, client := range map[string]*redis.Client{"redis": rdb, "no redis": nil} {
		env := newNewcomerRuleEnv(t)
		mreqSwap(t, &modRedisClient, func() *redis.Client { return client })
		first, second := env.member(0), env.member(0)
		for _, user := range []int64{first, first, second} {
			env.deliver(env.from(user, linkMessage), false)
		}
		if env.deleted() != 3 || len(env.notices()) != 2 {
			t.Errorf("%s: deleted %d, notices %d, want 3 and 2", name, env.deleted(), len(env.notices()))
		}
	}
}

// Two bot instances on one Redis, each given its own items of an album, record and notify once.
func TestNewcomerTwoInstances(t *testing.T) {
	server := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	mreqSwap(t, &modRedisClient, func() *redis.Client { return rdb })
	first := newNewcomerRuleEnv(t)
	second := *first
	second.dispatcher = ext.NewDispatcher(&ext.DispatcherOpts{})
	LoadBlacklists(second.dispatcher)
	user := first.member(0)
	for i := range 4 {
		msg := first.from(user, func(m *gotgbot.Message) {
			m.MediaGroupId, m.Caption = "newc-two", "t.me/spam"
		})
		if i%2 == 0 {
			first.deliver(msg, false)
		} else {
			second.deliver(msg, false)
		}
	}
	if len(first.records()) != 1 || len(first.notices()) != 1 {
		t.Fatalf("records %d, notices %d, want one each", len(first.records()), len(first.notices()))
	}
}

func TestNewcomerNoticeGroupCap(t *testing.T) {
	server := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	for name, client := range map[string]*redis.Client{"redis": rdb, "no redis": nil} {
		env := newNewcomerRuleEnv(t)
		mreqSwap(t, &modRedisClient, func() *redis.Client { return client })
		now := time.Unix(6000, 0)
		mreqSwap(t, &newcomerNoticeNow, func() time.Time { return now })
		for range 5 {
			env.deliver(env.from(env.member(0), linkMessage), false)
		}
		if env.deleted() != 5 || len(env.records()) != 5 || len(env.notices()) != 3 {
			t.Errorf("%s: deleted %d, records %d, notices %d, want 5, 5 and 3", name, env.deleted(), len(env.records()), len(env.notices()))
		}
		now = now.Add(time.Minute)
		env.deliver(env.from(env.member(0), linkMessage), false)
		if len(env.notices()) != 4 {
			t.Errorf("%s: notices in the next minute = %d, want 4", name, len(env.notices()))
		}
	}
}

// Newcomer deletions fill /why only after the punishments.
func TestNewcomerWhyKeepsPunishments(t *testing.T) {
	withRealLocales(t)
	chatID, userID := uniqueModuleChatID(), uniqueLinkOwnerID()
	manualRecordsCleanup(t, chatID)
	add := func(action, source, reason string) {
		t.Helper()
		if _, err := modrecords.Add(context.Background(), modrecords.Record{
			ChatID: chatID, TargetID: userID, ActorKind: modrecords.ActorRule, Action: action, Source: source, Reason: reason,
		}); err != nil {
			t.Fatal(err)
		}
	}
	add(modrecords.ActionMute, modrecords.SourceFlood, "")
	add(modrecords.ActionDelete, modrecords.SourceBlacklist, "")
	for range 25 {
		add(modrecords.ActionDelete, modrecords.SourceNewcomer, "")
	}
	why, err := whyRead(context.Background(), userID)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, r := range why.rows {
		counts[r.Source]++
	}
	if len(why.rows) != whyMaxRows || counts[modrecords.SourceFlood] != 1 || counts[modrecords.SourceBlacklist] != 0 || !why.more {
		t.Fatalf("rows %d by source %v, more %v", len(why.rows), counts, why.more)
	}

	// Nor does the message's size limit drop a punishment for a newer deletion.
	tr := i18n.MustNewTranslator("en")
	answer := whyAnswer{titles: map[int64]string{}, clocks: map[int64]*time.Location{}, appeals: map[int64]string{}, now: time.Now()}
	for i := range int64(20) {
		r := modrecords.Record{ChatID: -i - 1, Action: modrecords.ActionDelete, Source: modrecords.SourceNewcomer, Reason: strings.Repeat("d", 500)}
		if i >= 12 {
			r.Action, r.Source, r.Reason = modrecords.ActionWarn, modrecords.SourceCommand, fmt.Sprintf("warned-%d ", i)+strings.Repeat("w", 500)
		}
		answer.titles[r.ChatID], answer.clocks[r.ChatID] = strings.Repeat("g", 250), time.UTC
		answer.rows = append(answer.rows, r)
	}
	text, _ := whyRender(tr, answer)
	for i := 12; i < 20; i++ {
		if !strings.Contains(text, fmt.Sprintf("warned-%d", i)) {
			t.Errorf("/why dropped warn %d for a deletion:\n%s", i, text)
		}
	}
}

func TestNewcomerMentionOutsiders(t *testing.T) {
	env := newNewcomerRuleEnv(t)
	sender, friend, elsewhere := uniqueLinkOwnerID(), uniqueLinkOwnerID(), uniqueLinkOwnerID()
	for id, name := range map[int64]string{friend: "Friend_Seen", elsewhere: "seen_elsewhere"} {
		if err := user.UpdateUser(id, name, name); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.DB.Where("user_id = ?", id).Delete(&models.User{}) })
	}
	env.seen(friend)
	outsider := func(name string, mentioned *gotgbot.User) bool {
		return newcomerOutsider(env.bot, &env.chat, sender, name, mentioned,
			func() newcomerChannel { return newcomerLinkedChannel(env.bot, env.chat.Id) })
	}
	for name, want := range map[string]bool{
		"friend_seen": false, "theadmin": false, "XenobotTestBot": false, "thisgroup": false,
		"linkednews": false, "admin": false, "admins": false,
		"seen_elsewhere": true, "nobody_known": true, "SomeChannel": true, "other_bot": true,
	} {
		if got := outsider(name, nil); got != want {
			t.Errorf("@%s: outsider = %v, want %v", name, got, want)
		}
	}
	for id, want := range map[int64]bool{friend: false, env.admin.Id: false, 999: false, sender: false, elsewhere: true} {
		if got := outsider("", &gotgbot.User{Id: id}); got != want {
			t.Errorf("text mention of %d: outsider = %v, want %v", id, got, want)
		}
	}
	// An unknown answer is not a hit.
	mreqSwap(t, &newcomerSeenUsers, func(context.Context, int64) ([]int64, error) { return nil, errors.New("down") })
	if outsider("nobody_known", nil) || outsider("", &gotgbot.User{Id: elsewhere}) {
		t.Error("a failed lookup called somebody an outsider")
	}
}

// The linked channel is read once per message, however often it is mentioned.
func TestNewcomerLinkedChannelReadOnce(t *testing.T) {
	env := newNewcomerRuleEnv(t)
	newcomer := env.member(0)
	env.seen(newcomer)
	const name = "@linkednews "
	msg := env.from(newcomer, func(m *gotgbot.Message) {
		m.Text = strings.Repeat(name, 3)
		for i := range int64(3) {
			m.Entities = append(m.Entities, gotgbot.MessageEntity{Type: "mention", Offset: i * 12, Length: 11})
		}
	})
	env.deliver(msg, false)
	reads := 0
	for _, call := range env.client.callsFor("getChat") {
		if fmt.Sprint(call.Params["chat_id"]) == strconv.FormatInt(env.linked.Id, 10) {
			reads++
		}
	}
	if reads != 1 || env.deleted() != 0 {
		t.Fatalf("getChat of the linked channel = %d, deleted = %d, want 1 and 0", reads, env.deleted())
	}
}

func TestNewcomerRuleWithOtherFilters(t *testing.T) {
	env := newPhase52Env(t)
	chatID := env.chat.Id
	t.Cleanup(func() {
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatNewcomer{})
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatNewcomerSettings{})
	})
	if _, err := newcomers.Set(context.Background(), chatID, 1, func(s *newcomers.Settings) { s.NoLinks = true }); err != nil {
		t.Fatal(err)
	}
	run := func(text string) (counts phase52Counts, records []models.ChatModRecord) {
		user := env.newJoiner("Member")
		if err := newcomers.Joined(context.Background(), chatID, user.Id, time.Now()); err != nil {
			t.Fatal(err)
		}
		before := env.counts()
		db.DB.Where("chat_id = ?", chatID).Delete(&models.ChatModRecord{})
		env.send(env.message(user, text))
		after := env.counts()
		db.DB.Where("chat_id = ?", chatID).Find(&records)
		return phase52Counts{after.deleted - before.deleted, after.muted - before.muted, after.judged - before.judged}, records
	}
	// The AI filter would delete this too: the rule takes it, and it is not judged.
	counts, records := run(phase52Spam + " t.me/x")
	if counts != (phase52Counts{deleted: 1}) || len(records) != 1 || records[0].Source != modrecords.SourceNewcomer {
		t.Errorf("link spam: %+v, %+v", counts, records)
	}
	// The blacklist takes it first: the rule leaves it alone.
	counts, records = run("casino t.me/x")
	if counts.deleted != 1 || counts.muted != 1 || len(records) != 1 || records[0].Source != modrecords.SourceBlacklist {
		t.Errorf("listed word and link: %+v, %+v", counts, records)
	}
}
