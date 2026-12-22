package modules

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chats"
	"github.com/uasneppy/Xenobot-72/xenobot/db/deletion"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/modrecords"
	"github.com/uasneppy/Xenobot-72/xenobot/db/newcomers"
	"github.com/uasneppy/Xenobot-72/xenobot/db/user"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/cache"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/error_handling"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/formatting"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// What newcomers cannot post (Phase 54): a newcomer's message that breaks one of the group's four
// rules is deleted, with its whole album. Nothing here warns, mutes or bans, and whatever cannot be
// read keeps the message.

// The kinds a rule names, in the order they are asked; also the ends of the notice's locale keys.
const (
	newcomerKindLinks    = "links"
	newcomerKindForwards = "forwards"
	newcomerKindMedia    = "media"
	newcomerKindMentions = "mentions"
)

const (
	// newcomerSettingsMemoKey and newcomerVerdictKey keep one update's settings read and verdict,
	// which the AI filter, the picture check, the rule and the count share.
	newcomerSettingsMemoKey = "newcomer.settings"
	newcomerVerdictKey      = "newcomer.verdict"
	// newcomerTookKey is set on an update whose message the rule went to delete: true when the delete
	// did not fail. The repeat rule counts such a message all the same.
	newcomerTookKey = "newcomer.took"

	newcomerNoticeWindow = 5 * time.Minute
	// newcomerNoticePerMinute caps one group's notices, so a wave of newcomers cannot flood the chat.
	newcomerNoticePerMinute = 3
	// newcomerNoticeMax bounds the notices remembered in this process while Redis cannot.
	newcomerNoticeMax = 10_000
)

// Variables only so a test can fail the read of the members seen in a chat.
var newcomerSeenUsers = func(ctx context.Context, chatID int64) ([]int64, error) {
	return chats.GetChatUsersCachedContext(ctx, chatID)
}

// newcomerRuleHit names the first rule of s that msg breaks, "" for none. It reads nothing itself:
// outsider answers whether a mentioned name (without its @) or user is someone from outside the
// group, false when that cannot be told.
func newcomerRuleHit(
	msg *gotgbot.Message, view moderationView, s newcomers.Settings, outsider func(name string, mentioned *gotgbot.User) bool,
) string {
	switch {
	case s.NoLinks && newcomerHasLink(msg, view):
		return newcomerKindLinks
	case s.NoForwards && newcomerIsForward(msg):
		return newcomerKindForwards
	case s.NoMedia && newcomerHasMedia(msg):
		return newcomerKindMedia
	case s.NoMentions && newcomerMentions(msg, outsider):
		return newcomerKindMentions
	}
	return ""
}

// newcomerText is one written part of a message with its entities.
type newcomerText struct {
	text     string
	entities []gotgbot.MessageEntity
}

// newcomerTexts are the parts a member writes links and mentions in.
func newcomerTexts(msg *gotgbot.Message) []newcomerText {
	texts := []newcomerText{{msg.Text, msg.Entities}, {msg.Caption, msg.CaptionEntities}}
	if p := msg.Poll; p != nil {
		texts = append(texts, newcomerText{p.Question, p.QuestionEntities},
			newcomerText{p.Description, p.DescriptionEntities}, newcomerText{p.Explanation, p.ExplanationEntities})
		for _, o := range p.Options {
			texts = append(texts, newcomerText{o.Text, o.TextEntities})
		}
	}
	if c := msg.Checklist; c != nil {
		texts = append(texts, newcomerText{c.Title, c.TitleEntities})
		for _, t := range c.Tasks {
			texts = append(texts, newcomerText{t.Text, t.TextEntities})
		}
	}
	return texts
}

// newcomerPollMedia are the attachments of a poll, its explanation and its options.
func newcomerPollMedia(poll *gotgbot.Poll) []*gotgbot.PollMedia {
	if poll == nil {
		return nil
	}
	media := []*gotgbot.PollMedia{poll.Media, poll.ExplanationMedia}
	for _, o := range poll.Options {
		media = append(media, o.Media)
	}
	return slices.DeleteFunc(media, func(m *gotgbot.PollMedia) bool { return m == nil })
}

// newcomerRich is what the blocks of a rich message hold.
type newcomerRich struct {
	link, media bool
	names       []string
	users       []gotgbot.User
}

// newcomerRichOf walks a rich message in its wire form, where every block and every piece of text
// names its type, so no kind of nesting is missed.
func newcomerRichOf(msg *gotgbot.Message) (found newcomerRich) {
	if msg.RichMessage == nil {
		return found
	}
	raw, err := json.Marshal(msg.RichMessage)
	if err != nil {
		return found
	}
	var tree any
	if json.Unmarshal(raw, &tree) != nil {
		return found
	}
	var walk func(any)
	walk = func(node any) {
		switch v := node.(type) {
		case string:
			found.link = found.link || aispamURLPattern.MatchString(v)
		case []any:
			for _, child := range v {
				walk(child)
			}
		case map[string]any:
			if url, _ := v["url"].(string); url != "" {
				found.link = true
			}
			switch v["type"] {
			case "url":
				found.link = true
			case "mention":
				if name, _ := v["username"].(string); name != "" {
					found.names = append(found.names, strings.TrimPrefix(name, "@"))
				}
			case "text_mention":
				if u, ok := v["user"].(map[string]any); ok {
					if id, ok := u["id"].(float64); ok {
						found.users = append(found.users, gotgbot.User{Id: int64(id)})
					}
				}
			case "photo", "video", "animation", "audio", "voice_note", "document":
				found.media = true
			}
			for _, child := range v {
				walk(child)
			}
		}
	}
	walk(tree)
	return found
}

func newcomerLinkEntity(entities []gotgbot.MessageEntity) bool {
	return slices.ContainsFunc(entities, func(e gotgbot.MessageEntity) bool {
		return e.Type == "url" || e.Type == "text_link" || e.Url != ""
	})
}

// newcomerHasLink reports a written link (t.me included) or link entity, in the message or in what
// it quotes from another chat, and a link button, link preview or linked attachment.
func newcomerHasLink(msg *gotgbot.Message, view moderationView) bool {
	if aispamURLPattern.MatchString(view.Own) || aispamURLPattern.MatchString(view.QuotedExternal) {
		return true
	}
	if view.QuotedExternal != "" && msg.Quote != nil && newcomerLinkEntity(msg.Quote.Entities) {
		return true
	}
	for _, t := range newcomerTexts(msg) {
		if newcomerLinkEntity(t.entities) || aispamURLPattern.MatchString(t.text) {
			return true
		}
	}
	if o := msg.LinkPreviewOptions; o != nil && !o.IsDisabled && o.Url != "" {
		return true
	}
	if slices.ContainsFunc(newcomerPollMedia(msg.Poll), func(m *gotgbot.PollMedia) bool { return m.Link != nil }) {
		return true
	}
	if msg.ReplyMarkup != nil {
		for _, row := range msg.ReplyMarkup.InlineKeyboard {
			if slices.ContainsFunc(row, func(button gotgbot.InlineKeyboardButton) bool { return button.Url != "" }) {
				return true
			}
		}
	}
	return newcomerRichOf(msg).link
}

// newcomerIsForward reports a forward, a shared story, or a quote from another chat. A reply across
// the topics of one forum is not one.
func newcomerIsForward(msg *gotgbot.Message) bool {
	reply := msg.ExternalReply
	return msg.ForwardOrigin != nil || msg.Story != nil ||
		(reply != nil && (reply.Chat == nil || reply.Chat.Id != msg.Chat.Id))
}

func newcomerHasMedia(msg *gotgbot.Message) bool {
	attached := len(msg.Photo) > 0 || msg.Video != nil || msg.Animation != nil || msg.Document != nil ||
		msg.Audio != nil || msg.Voice != nil || msg.VideoNote != nil || msg.Sticker != nil ||
		msg.PaidMedia != nil || msg.LivePhoto != nil
	inPoll := func(m *gotgbot.PollMedia) bool {
		return len(m.Photo) > 0 || m.Video != nil || m.Animation != nil || m.Document != nil ||
			m.Audio != nil || m.Sticker != nil || m.LivePhoto != nil
	}
	return attached || slices.ContainsFunc(newcomerPollMedia(msg.Poll), inPoll) || newcomerRichOf(msg).media
}

func newcomerMentions(msg *gotgbot.Message, outsider func(string, *gotgbot.User) bool) bool {
	for _, t := range newcomerTexts(msg) {
		for _, e := range t.entities {
			switch {
			case e.Type == "mention":
				name := strings.TrimPrefix(extractEntityText(t.text, e.Offset, e.Length), "@")
				if name != "" && outsider(name, nil) {
					return true
				}
			case e.Type == "text_mention" && e.User != nil:
				if outsider("", e.User) {
					return true
				}
			}
		}
	}
	// A shared contact points at a person as a mention does; one without a user ID is nobody seen here.
	if c := msg.Contact; c != nil && (c.UserId == 0 || outsider("", &gotgbot.User{Id: c.UserId})) {
		return true
	}
	rich := newcomerRichOf(msg)
	return slices.ContainsFunc(rich.names, func(name string) bool { return outsider(name, nil) }) ||
		slices.ContainsFunc(rich.users, func(u gotgbot.User) bool { return outsider("", &u) })
}

// newcomerOutsider reports whether the mentioned name or user is someone the bot has not seen in
// this chat. The sender, the bot, the group's name, its administrators, its linked channel and the
// words that call the admins are never outsiders, and neither is anyone a failed lookup leaves open.
func newcomerOutsider(
	b *gotgbot.Bot, chat *gotgbot.Chat, senderID int64, name string, mentioned *gotgbot.User,
	channel func() newcomerChannel,
) bool {
	same := func(other string) bool { return name != "" && strings.EqualFold(name, other) }
	var id int64
	if mentioned != nil {
		id = mentioned.Id
		if id == b.Id || id == senderID {
			return false
		}
	} else if same(b.Username) || same(chat.Username) || same("admin") || same("admins") {
		return false
	}

	ctx, cancel := context.WithTimeout(context.Background(), newcomerTimeout)
	defer cancel()
	if newcomerMaySeen(ctx, chat.Id, senderID, name, id) {
		return false
	}
	admins := cache.LoadAdminCache(b, chat.Id)
	if !admins.Cached || len(admins.UserInfo) == 0 {
		return false
	}
	for _, a := range admins.UserInfo {
		if (mentioned != nil && a.User.Id == id) || same(a.User.Username) {
			return false
		}
	}
	if mentioned != nil {
		return true
	}
	linked := channel()
	return !linked.unknown && !same(linked.name)
}

// newcomerMaySeen reports whether the user (id, or else whoever holds name) was seen in this chat,
// or may have been: true when that cannot be read.
func newcomerMaySeen(ctx context.Context, chatID, senderID int64, name string, id int64) bool {
	seen, err := newcomerSeenUsers(ctx, chatID)
	if err != nil {
		newcomerWarnf(chatID, "the members seen could not be read", err)
		return true
	}
	if id != 0 {
		return slices.Contains(seen, id)
	}
	known, err := user.FindUsersByUsername(name, 10)
	if err != nil {
		newcomerWarnf(chatID, "a mentioned name could not be looked up", err)
		return true
	}
	return slices.ContainsFunc(known, func(u models.User) bool {
		return u.UserId == senderID || slices.Contains(seen, u.UserId)
	})
}

// newcomerChannel is the group's linked channel: its public name, empty for none, and whether
// Telegram could not say (any name could then be it).
type newcomerChannel struct {
	name    string
	unknown bool
}

func newcomerLinkedChannel(b *gotgbot.Bot, chatID int64) newcomerChannel {
	ctx, cancel := context.WithTimeout(context.Background(), newcomerTimeout)
	defer cancel()
	linked, known := memberReqLinkedChannel(ctx, b, chatID, memberReqLookupMode{})
	if !known {
		return newcomerChannel{unknown: true}
	}
	if linked == 0 {
		return newcomerChannel{}
	}
	channel, err := b.GetChatWithContext(ctx, linked, nil)
	if err != nil {
		// A channel the bot may not look at is private, so it has no name to mention.
		return newcomerChannel{unknown: !isTelegramClientError(err)}
	}
	return newcomerChannel{name: channel.Username}
}

// newcomerSettingsOf reads the group's settings once per update. Unreadable settings are all off.
func newcomerSettingsOf(ctx *ext.Context, chatID int64) newcomers.Settings {
	if memo, ok := ctx.Data[newcomerSettingsMemoKey].(newcomers.Settings); ok {
		return memo
	}
	readCtx, cancel := context.WithTimeout(context.Background(), newcomerTimeout)
	defer cancel()
	settings, err := newcomers.Get(readCtx, chatID)
	if err != nil {
		newcomerWarnf(chatID, "the settings could not be read", err)
		settings = newcomers.Settings{}
	}
	newcomerMemo(ctx, newcomerSettingsMemoKey, settings)
	return settings
}

func newcomerMemo(ctx *ext.Context, key string, value any) {
	if ctx.Data == nil {
		ctx.Data = map[string]any{}
	}
	ctx.Data[key] = value
}

// newcomerVerdict names the rule the update's message breaks and its sender is bound by, "" for
// none, and "" for a message the blacklist, a lock or antiflood is removing or the forward blocklist
// acted on: that one is theirs. The rest is asked once per update.
func newcomerVerdict(b *gotgbot.Bot, ctx *ext.Context) string {
	if acted, _ := ctx.Data[updateUncleanKey].(bool); acted || updateRemovedByModeration(ctx) {
		return ""
	}
	if kind, ok := ctx.Data[newcomerVerdictKey].(string); ok {
		return kind
	}
	kind := newcomerJudge(b, ctx)
	newcomerMemo(ctx, newcomerVerdictKey, kind)
	return kind
}

// newcomerJudge asks cheapest first: the settings, the message, the sender's shape, and only for a
// message that breaks a rule the Staff Group, the member's row, the exemptions and the mentions.
func newcomerJudge(b *gotgbot.Bot, ctx *ext.Context) string {
	msg := ctx.Message
	if msg == nil {
		msg = ctx.EditedMessage
	}
	if msg == nil || (msg.Chat.Type != "group" && msg.Chat.Type != "supergroup") || modStaleEdit(ctx) {
		return ""
	}
	s := newcomerSettingsOf(ctx, msg.Chat.Id)
	if !s.NoLinks && !s.NoForwards && !s.NoMedia && !s.NoMentions {
		return ""
	}
	userID, ok := raidFloodSenderCounts(b, ctx)
	if !ok || ctx.EffectiveSender.User.IsBot {
		return ""
	}
	view := moderationViewOf(msg)
	// Any mention may be a hit until it is looked up.
	if newcomerRuleHit(msg, view, s, func(string, *gotgbot.User) bool { return true }) == "" {
		return ""
	}
	if presenceIsStaffGroupMemo(ctx, msg.Chat.Id) {
		return ""
	}
	if !newcomerRowOf(ctx, msg.Chat.Id, userID).isNew {
		return ""
	}
	if memberDeletionExempt(b, msg.Chat.Id, userID) {
		return ""
	}
	// The linked channel is read once for the message, however many names it mentions.
	channel := sync.OnceValue(func() newcomerChannel { return newcomerLinkedChannel(b, msg.Chat.Id) })
	return newcomerRuleHit(msg, view, s, func(name string, mentioned *gotgbot.User) bool {
		return newcomerOutsider(b, &msg.Chat, userID, name, mentioned, channel)
	})
}

// newcomerWillRemove reports whether the rule, which runs later, is going to delete the message:
// the AI filter and the picture check then leave it alone.
func newcomerWillRemove(b *gotgbot.Bot, ctx *ext.Context) bool {
	return newcomerVerdict(b, ctx) != "" && chat_status.CanBotDelete(b, ctx, ctx.EffectiveChat)
}

// newcomerWatcher applies the rules, right after the blacklist in its group, to new messages and
// edits. It takes no punishment claim. It never ends an update.
func (moduleStruct) newcomerWatcher(b *gotgbot.Bot, ctx *ext.Context) (result error) {
	result = ext.ContinueGroups
	defer error_handling.RecoverFromPanic("newcomerWatcher", "Newcomers")

	kind := newcomerVerdict(b, ctx)
	if kind == "" {
		return result
	}
	msg := ctx.EffectiveMessage
	markUpdateUnclean(ctx) // never counts toward trust, deleted or not
	if !chat_status.CanBotDelete(b, ctx, &msg.Chat) {
		return result
	}
	markUpdateModerated(ctx)
	item := modItemOf(msg)
	item.taken = albumTaken(ctx)
	removed := modRemoveModerated(b, item, modDeleteSingle(b, msg.Chat.Id, msg.MessageId))
	newcomerMemo(ctx, newcomerTookKey, removed.err == nil)
	if modIsEdit(ctx) {
		// The log watcher recorded the earlier text and skips this edit.
		chatForgetModerated(msg.Chat.Id, msg.MessageId)
	}
	if removed.err != nil {
		newcomerWarnf(msg.Chat.Id, "a message could not be deleted", removed.err)
	}
	// Gone already, or a further item of an album: one deletion is one record and one notice.
	if !removed.confirmed || !removed.first {
		return result
	}
	member := ctx.EffectiveSender.User
	newcomerNotice(b, msg, member, kind)
	recordModeration(b, modEntry{
		Chat: &msg.Chat, TargetID: member.Id, TargetName: member.FirstName, ActorKind: modrecords.ActorRule,
		Action: modrecords.ActionDelete, Source: modrecords.SourceNewcomer, MessageID: msg.MessageId,
	})
	return result
}

// newcomerNotice says in the group what the member may not post yet, once per member per window.
func newcomerNotice(b *gotgbot.Bot, msg *gotgbot.Message, member *gotgbot.User, kind string) {
	if !newcomerNoticeAllow(msg.Chat.Id, member.Id) {
		return
	}
	newcomerSendNotice(b, msg, "newcomers_notice_"+kind,
		i18n.TranslationParams{"user": memberReqMention(*member, strconv.FormatInt(member.Id, 10))})
}

// newcomerSendNotice posts a rule's notice in the message's topic, to be deleted as the bot's
// automatic messages are.
func newcomerSendNotice(b *gotgbot.Bot, msg *gotgbot.Message, key string, params i18n.TranslationParams) {
	tr := i18n.MustNewTranslator(lang.GetLanguage(&ext.Context{EffectiveChat: &msg.Chat}))
	text, err := tr.GetString(key, params)
	if err != nil || text == "" {
		log.WithField("chat_id", msg.Chat.Id).Warnf("[Newcomers] no notice text for %s", key)
		return
	}
	opts := &gotgbot.SendMessageOpts{ParseMode: formatting.HTML}
	if msg.IsTopicMessage {
		opts.MessageThreadId = msg.MessageThreadId
	}
	sent, err := helpers.SendMessageWithErrorHandling(b, msg.Chat.Id, text, opts)
	if err != nil {
		newcomerWarnf(msg.Chat.Id, "a notice could not be sent", err)
		return
	}
	scheduleBotMessage(sent, deletion.KindBotAuto)
}

// newcomerNoticeNow dates the group's minute. A variable only so a test can stand it still.
var newcomerNoticeNow = time.Now

// newcomerNotices limits the notices in this process while Redis cannot.
var newcomerNotices = struct {
	sync.Mutex
	until  map[[2]int64]time.Time // a member's window
	minute int64
	sent   map[int64]int // a group's notices of that minute
}{until: map[[2]int64]time.Time{}, sent: map[int64]int{}}

// newcomerNoticeAllow takes the member's one notice of the window and one of the group's of the
// minute, with the AI spam notice's script, or in this process while Redis cannot answer.
func newcomerNoticeAllow(chatID, userID int64) bool {
	now := newcomerNoticeNow()
	minute := now.Unix() / 60
	if client := modRedisClient(); client != nil {
		ctx, cancel := context.WithTimeout(context.Background(), raidRedisTimeout)
		defer cancel()
		prefix := "xenobot:mod:newcnote:{" + strconv.FormatInt(chatID, 10) + "}:"
		allowed, err := aispamNoticeScript.Run(ctx, client,
			[]string{prefix + "u:" + strconv.FormatInt(userID, 10), prefix + "m:" + strconv.FormatInt(minute, 10)},
			int64(newcomerNoticeWindow/time.Second), newcomerNoticePerMinute, 120).Int64()
		if err == nil {
			return allowed == 1
		}
	}
	newcomerNotices.Lock()
	defer newcomerNotices.Unlock()
	key := [2]int64{chatID, userID}
	if now.Before(newcomerNotices.until[key]) {
		return false
	}
	if len(newcomerNotices.until) >= newcomerNoticeMax {
		for k, until := range newcomerNotices.until {
			if !now.Before(until) {
				delete(newcomerNotices.until, k)
			}
		}
		if len(newcomerNotices.until) >= newcomerNoticeMax {
			return false
		}
	}
	newcomerNotices.until[key] = now.Add(newcomerNoticeWindow)
	if newcomerNotices.minute != minute {
		newcomerNotices.minute = minute
		clear(newcomerNotices.sent)
	}
	newcomerNotices.sent[chatID]++
	return newcomerNotices.sent[chatID] <= newcomerNoticePerMinute
}
