package modules

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"
)

// moderationView is what the blacklist and the AI spam filter judge of one message.
type moderationView struct {
	// Own is what the member's message says and links to, one part per line: text, caption, poll and
	// their link targets, then every other form of moderationMoreText and moderationMoreLinks.
	Own string
	// QuotedExternal is the part quoted from another chat, its link targets and that
	// chat's title. A quote of this group's own messages is never in it, so nobody is
	// judged for quoting a spammer.
	QuotedExternal string
}

func moderationViewOf(msg *gotgbot.Message) moderationView {
	if msg == nil {
		return moderationView{}
	}
	own := []string{buildModerationMatchText(msg), moderationPollText(msg.Poll)}
	view := moderationView{Own: joinNonEmpty(append(own, moderationPollLinks(msg.Poll)...)...)}
	view.Own = joinNonEmpty(append([]string{view.Own}, moderationMoreText(msg)...)...)
	for _, link := range moderationMoreLinks(msg) {
		// A link the message already shows is not repeated.
		if !strings.Contains(view.Own, link) {
			view.Own = joinNonEmpty(view.Own, link)
		}
	}

	if !moderationQuotesOutside(msg) {
		return view
	}
	var parts []string
	if msg.Quote != nil {
		parts = append(parts, msg.Quote.Text)
		parts = append(parts, extractEntityURLs(msg.Quote.Text, msg.Quote.Entities)...)
	}
	view.QuotedExternal = joinNonEmpty(append(parts, externalReplyTitle(msg.ExternalReply))...)
	return view
}

// moderationQuotesOutside reports a reply to another chat's message. Telegram also sets external_reply
// for a reply across topics of one forum, which is not another chat.
func moderationQuotesOutside(msg *gotgbot.Message) bool {
	reply := msg.ExternalReply
	return reply != nil && (reply.Chat == nil || reply.Chat.Id != msg.Chat.Id)
}

// externalReplyTitle is the title of the chat an external reply comes from, "" for a
// private person's message.
func externalReplyTitle(reply *gotgbot.ExternalReplyInfo) string {
	if reply.Origin != nil {
		origin := reply.Origin.MergeMessageOrigin()
		if origin.Chat != nil {
			return origin.Chat.Title
		}
		if origin.SenderChat != nil {
			return origin.SenderChat.Title
		}
	}
	if reply.Chat != nil {
		return reply.Chat.Title
	}
	return ""
}

// moderationPollText is the poll question, its options, description and quiz explanation,
// one per line.
func moderationPollText(poll *gotgbot.Poll) string {
	if poll == nil {
		return ""
	}
	parts := []string{poll.Question}
	for _, option := range poll.Options {
		parts = append(parts, option.Text)
	}
	return joinNonEmpty(append(parts, poll.Description, poll.Explanation)...)
}

// moderationPollLinks are the link targets of the poll's description and quiz explanation.
func moderationPollLinks(poll *gotgbot.Poll) []string {
	if poll == nil {
		return nil
	}
	links := extractEntityURLs(poll.Description, poll.DescriptionEntities)
	return append(links, extractEntityURLs(poll.Explanation, poll.ExplanationEntities)...)
}

// joinNonEmpty joins the parts that hold anything but white space, one per line.
func joinNonEmpty(parts ...string) string {
	kept := make([]string, 0, len(parts))
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, "\n")
}

// moderationRichText is the text of a rich message, "" for none: what the library's PlainText gives,
// then the parts it leaves out at any depth (folded quotes, the captions of tables and files, buttons
// inside a line).
func moderationRichText(rich *gotgbot.RichMessage) string {
	if rich == nil {
		return ""
	}
	// The library's own walk does not enter a quotation or a list, so the parts come from moderationRichOf.
	extra := moderationRichOf(&gotgbot.Message{RichMessage: rich}).extra
	return joinNonEmpty(append([]string{rich.PlainText()}, extra...)...)
}

// moderationWireText is the plain text of a rich text in its wire form, as gotgbot.RichTextContent
// gives it: the runs joined with nothing between them.
func moderationWireText(node any) string {
	switch v := node.(type) {
	case string:
		return v
	case []any:
		var text strings.Builder
		for _, child := range v {
			text.WriteString(moderationWireText(child))
		}
		return text.String()
	case map[string]any:
		if expression, ok := v["expression"].(string); ok {
			return expression
		}
		if alternative, ok := v["alternative_text"].(string); ok {
			return alternative
		}
		return moderationWireText(v["text"])
	}
	return ""
}

// moderationWireExtra are the texts of one block or button that PlainText leaves out.
func moderationWireExtra(node map[string]any) []string {
	var parts []any
	switch node["type"] {
	case gotgbot.RichBlockTypeExpandableBlockquote:
		parts = []any{node["text"], node["credit"]}
	case gotgbot.RichBlockTypeTable:
		parts = []any{node["caption"]}
	case gotgbot.RichBlockTypeDocument:
		if caption, ok := node["caption"].(map[string]any); ok {
			parts = []any{caption["text"], caption["credit"]}
		}
	case gotgbot.RichTextTypeButton:
		if button, ok := node["button"].(map[string]any); ok {
			parts = []any{button["text"]}
		}
	}
	texts := make([]string, 0, len(parts))
	for _, part := range parts {
		texts = append(texts, moderationWireText(part))
	}
	return texts
}

// moderationChecklistText is the title and the tasks of a checklist, one per line.
func moderationChecklistText(list *gotgbot.Checklist) string {
	if list == nil {
		return ""
	}
	parts := []string{list.Title}
	for _, task := range list.Tasks {
		parts = append(parts, task.Text)
	}
	return joinNonEmpty(parts...)
}

// moderationMoreText are the words a message carries outside its text, caption and poll: a rich message,
// a checklist, a contact, the title of a shared story or giveaway, a venue, a game, an invoice and the
// labels of link buttons. File names are not read.
func moderationMoreText(msg *gotgbot.Message) []string {
	parts := []string{moderationRichText(msg.RichMessage), moderationChecklistText(msg.Checklist)}
	if c := msg.Contact; c != nil {
		parts = append(parts, strings.TrimSpace(c.FirstName+" "+c.LastName), c.PhoneNumber)
	}
	if msg.Story != nil {
		parts = append(parts, msg.Story.Chat.Title)
	}
	if g := msg.Giveaway; g != nil {
		for _, chat := range g.Chats {
			parts = append(parts, chat.Title)
		}
		parts = append(parts, g.PrizeDescription)
	}
	if w := msg.GiveawayWinners; w != nil {
		parts = append(parts, w.Chat.Title, w.PrizeDescription)
	}
	if v := msg.Venue; v != nil {
		parts = append(parts, v.Title, v.Address)
	}
	if g := msg.Game; g != nil {
		parts = append(parts, g.Title, g.Description, g.Text)
	}
	if i := msg.Invoice; i != nil {
		parts = append(parts, i.Title, i.Description)
	}
	for _, button := range moderationLinkButtons(msg) {
		parts = append(parts, button.Text)
	}
	return parts
}

// moderationMoreLinks are the link targets a message carries outside its text, caption and poll texts:
// of a rich message, a checklist, a poll attachment, a contact's card, its buttons and the link its
// preview shows.
func moderationMoreLinks(msg *gotgbot.Message) []string {
	links := moderationRichOf(msg).links
	if list := msg.Checklist; list != nil {
		links = append(links, extractEntityURLs(list.Title, list.TitleEntities)...)
		for _, task := range list.Tasks {
			links = append(links, extractEntityURLs(task.Text, task.TextEntities)...)
		}
	}
	for _, media := range moderationPollMedia(msg.Poll) {
		if media.Link != nil {
			links = append(links, media.Link.Url)
		}
	}
	if msg.Contact != nil {
		links = append(links, moderationVcardLinks(msg.Contact.Vcard)...)
	}
	for _, button := range moderationLinkButtons(msg) {
		links = append(links, moderationButtonURL(button))
	}
	if o := msg.LinkPreviewOptions; o != nil && !o.IsDisabled {
		links = append(links, o.Url)
	}
	return slices.DeleteFunc(links, func(link string) bool { return strings.TrimSpace(link) == "" })
}

// moderationVcardLinks are the links of a contact's card: its URL lines, and any other link written in it.
func moderationVcardLinks(vcard string) []string {
	links := aispamURLPattern.FindAllString(vcard, -1)
	for line := range strings.Lines(vcard) {
		name, value, _ := strings.Cut(strings.TrimSpace(line), ":")
		name, _, _ = strings.Cut(name, ";")
		if name = name[strings.LastIndex(name, ".")+1:]; strings.EqualFold(name, "URL") && !slices.Contains(links, value) {
			links = append([]string{value}, links...)
		}
	}
	return links
}

// moderationButtonURL is where a button leads, "" for one that opens nothing.
func moderationButtonURL(button gotgbot.InlineKeyboardButton) string {
	switch {
	case button.Url != "":
		return button.Url
	case button.WebApp != nil:
		return button.WebApp.Url
	case button.LoginUrl != nil:
		return button.LoginUrl.Url
	}
	return ""
}

func moderationLinkButtons(msg *gotgbot.Message) (buttons []gotgbot.InlineKeyboardButton) {
	if msg.ReplyMarkup == nil {
		return nil
	}
	for _, row := range msg.ReplyMarkup.InlineKeyboard {
		for _, button := range row {
			if moderationButtonURL(button) != "" {
				buttons = append(buttons, button)
			}
		}
	}
	return buttons
}

// moderationText is one written part of a message with its entities.
type moderationText struct {
	text     string
	entities []gotgbot.MessageEntity
}

// moderationTexts are the parts a member writes links and mentions in.
func moderationTexts(msg *gotgbot.Message) []moderationText {
	texts := []moderationText{{msg.Text, msg.Entities}, {msg.Caption, msg.CaptionEntities}}
	if p := msg.Poll; p != nil {
		texts = append(texts, moderationText{p.Question, p.QuestionEntities},
			moderationText{p.Description, p.DescriptionEntities}, moderationText{p.Explanation, p.ExplanationEntities})
		for _, o := range p.Options {
			texts = append(texts, moderationText{o.Text, o.TextEntities})
		}
	}
	if c := msg.Checklist; c != nil {
		texts = append(texts, moderationText{c.Title, c.TitleEntities})
		for _, t := range c.Tasks {
			texts = append(texts, moderationText{t.Text, t.TextEntities})
		}
	}
	return texts
}

// moderationPollMedia are the attachments of a poll, its explanation and its options.
func moderationPollMedia(poll *gotgbot.Poll) []*gotgbot.PollMedia {
	if poll == nil {
		return nil
	}
	media := []*gotgbot.PollMedia{poll.Media, poll.ExplanationMedia}
	for _, o := range poll.Options {
		media = append(media, o.Media)
	}
	return slices.DeleteFunc(media, func(m *gotgbot.PollMedia) bool { return m == nil })
}

// moderationRich is what the blocks of a rich message hold beside their text.
type moderationRich struct {
	link, media bool
	links       []string
	// written are the links found in the blocks' text; unread is a link with no target.
	written   []string
	unread    bool
	names     []string
	users     []gotgbot.User
	documents []gotgbot.Document
	// extra are the texts PlainText leaves out, in the order of the blocks.
	extra []string
}

// moderationRichOf walks a rich message in its wire form, where every block and every piece of text
// names its type, so no kind of nesting is missed.
func moderationRichOf(msg *gotgbot.Message) (found moderationRich) {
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
			if matches := aispamURLPattern.FindAllString(v, -1); matches != nil {
				found.link = true
				found.written = append(found.written, matches...)
			}
		case []any:
			for _, child := range v {
				walk(child)
			}
		case map[string]any:
			if url, _ := v["url"].(string); url != "" {
				found.link = true
				found.links = append(found.links, url)
			}
			found.extra = append(found.extra, moderationWireExtra(v)...)
			switch v["type"] {
			case "url":
				found.link = true
				if url, _ := v["url"].(string); url == "" {
					found.unread = true
				}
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
				if file, ok := v["document"].(map[string]any); ok {
					name, _ := file["file_name"].(string)
					mimeType, _ := file["mime_type"].(string)
					found.documents = append(found.documents, gotgbot.Document{FileName: name, MimeType: mimeType})
				}
			}
			// In the order of the names, so one message always gives one list.
			for _, name := range slices.Sorted(maps.Keys(v)) {
				walk(v[name])
			}
		}
	}
	walk(tree)
	return found
}

func moderationLinkEntity(entities []gotgbot.MessageEntity) bool {
	return slices.ContainsFunc(entities, func(e gotgbot.MessageEntity) bool {
		return e.Type == "url" || e.Type == "text_link" || e.Url != ""
	})
}

// moderationHasLink reports a link a reader can tap, in any form of the message or in what it quotes
// from another chat. The url lock and the newcomer rules share it.
func moderationHasLink(msg *gotgbot.Message) bool {
	if len(moderationMoreLinks(msg)) > 0 || moderationRichOf(msg).link {
		return true
	}
	if slices.ContainsFunc(moderationTexts(msg), func(t moderationText) bool { return moderationLinkEntity(t.entities) }) {
		return true
	}
	return msg.Quote != nil && moderationLinkEntity(msg.Quote.Entities) && moderationQuotesOutside(msg)
}

// MatchText is everything the word lists are matched against.
func (v moderationView) MatchText() string {
	return joinNonEmpty(v.Own, v.QuotedExternal)
}

// Hash identifies what was judged: 16 hex digits of a SHA-256 over both parts and any extra
// text a judge is also sent, each length-prefixed so that text moving between them changes it.
func (v moderationView) Hash(extra ...string) string {
	buf := fmt.Appendf(nil, "%d:%s%d:%s", len(v.Own), v.Own, len(v.QuotedExternal), v.QuotedExternal)
	for _, part := range extra {
		buf = fmt.Appendf(buf, "%d:%s", len(part), part)
	}
	sum := sha256.Sum256(buf)
	return hex.EncodeToString(sum[:8])
}

// buildModerationMatchText builds a unified searchable string for moderation.
// It includes message text, caption text, and URL entities from both.
func buildModerationMatchText(msg *gotgbot.Message) string {
	if msg == nil {
		return ""
	}

	// No entities means no URL can be extracted: skip the slice/map allocations
	// and reproduce the trim + dedupe of Text and Caption directly.
	if len(msg.Entities) == 0 && len(msg.CaptionEntities) == 0 {
		text := strings.TrimSpace(msg.Text)
		caption := strings.TrimSpace(msg.Caption)
		switch {
		case text == "":
			return caption
		case caption == "" || caption == text:
			return text
		default:
			return text + "\n" + caption
		}
	}

	parts := make([]string, 0, 4)
	seen := make(map[string]struct{})
	appendUnique := func(s string) {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" {
			return
		}
		if _, ok := seen[trimmed]; ok {
			return
		}
		seen[trimmed] = struct{}{}
		parts = append(parts, trimmed)
	}

	appendUnique(msg.Text)
	appendUnique(msg.Caption)

	for _, url := range extractEntityURLs(msg.Text, msg.Entities) {
		appendUnique(url)
	}
	for _, url := range extractEntityURLs(msg.Caption, msg.CaptionEntities) {
		appendUnique(url)
	}

	return strings.Join(parts, "\n")
}

func extractEntityURLs(source string, entities []gotgbot.MessageEntity) []string {
	if len(entities) == 0 {
		return nil
	}

	// Allocate lazily: most messages carry entities that are not URLs.
	var urls []string
	for _, entity := range entities {
		if entity.Url != "" {
			urls = append(urls, entity.Url)
			continue
		}
		// "url" entities store raw links in the text/caption itself.
		if entity.Type == "url" {
			if extracted := extractEntityText(source, entity.Offset, entity.Length); extracted != "" {
				urls = append(urls, extracted)
			}
		}
	}
	if urls == nil {
		return []string{}
	}
	return urls
}

// extractEntityText returns the UTF-16 code-unit range [offset, offset+length)
// of source. The walk is single pass: encoding the whole source per entity is
// wasteful for messages with many links. Boundary handling matches
// utf16.Encode/Decode round tripping, including code units that split a
// surrogate pair (those decode to U+FFFD).
func extractEntityText(source string, offset, length int64) string {
	if source == "" || offset < 0 || length <= 0 {
		return ""
	}

	end := offset + length
	var (
		unit int64
		b    strings.Builder
	)
	// Code units never outnumber source bytes, so this stays bounded.
	b.Grow(int(min(length, int64(len(source)))))
	for _, r := range source {
		if unit >= end {
			return b.String()
		}

		width := int64(1)
		if r > 0xFFFF {
			width = 2
		}

		covered := min(unit+width, end) - max(unit, offset)
		switch {
		case covered == width:
			b.WriteRune(r)
		case covered > 0:
			b.WriteRune(utf8.RuneError)
		}
		unit += width
	}

	// Whole source walked: apply the same range check utf16.Encode would have.
	if offset >= unit || length > unit-offset {
		return ""
	}
	return b.String()
}
