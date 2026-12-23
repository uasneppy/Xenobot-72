package modules

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/extraction"
)

// What people ask the companion to do must really happen, so no model answers it: "remember ..." saves a note
// (chat_remember.go) and an admin's "be quiet" stops what the bot starts by itself (chat_quiet.go). The conversation
// watcher looks for the fixed words here before a message opens or joins a burst. The words of all 8 languages work in
// every group.

type chatPhraseKind int

const (
	chatPhraseNone chatPhraseKind = iota
	chatPhraseRemember
	chatPhraseQuiet
)

// chatPhrase is what a message asks for in the fixed words: the fact to save, "" when only the word was written, or
// how long to be quiet, negative when the time is out of bounds and until the next morning when morning is set.
// inTalk marks words that nobody addressed to the bot (chatQuietInTalk).
type chatPhrase struct {
	kind    chatPhraseKind
	fact    string
	span    time.Duration
	morning bool
	inTalk  bool
}

// The words are lower case and hold no apostrophe (chatCutWords skips those of the text).
var (
	// chatRememberOrders are the words that can only be an order. A question mark after them asks for a nod
	// ("запам'ятай, що я веган, добре?"); after every other word of chatRememberWords it makes a question of the text
	// ("remember me?").
	chatRememberOrders = []string{"запамятайте", "запамятай", "запомните", "запомни"}
	chatRememberWords  = slices.Concat(chatRememberOrders, []string{
		"remember", "recuerda", "souviens-toi", "retiens",
		"lembre-se", "lembra-te", "lembra", "ingatlah", "ingat", "याद रखो", "याद रखना", "याद रखें",
	})
	// chatRememberAsks right after such an order make it a question all the same ("запам'ятай, як мене звати?").
	chatRememberAsks = []string{
		"хто", "як", "коли", "де", "чому", "навіщо", "скільки", "який", "яка", "яке", "які", "куди", "звідки", "чи", "чий", "чия", "чиє", "чиї",
		"кто", "как", "когда", "где", "почему", "зачем", "сколько", "какой", "какая", "какое", "какие", "куда", "откуда", "чей", "чья", "чьё", "чьи",
	}
	// chatPhraseNods ask for a yes at the end of a request and are no part of what it asks for.
	chatPhraseNods = []string{
		"добре", "гаразд", "домовились", "будь ласка", "ок", "окей", "ok", "okay", "хорошо", "ладно", "договорились", "пожалуйста",
	}
	// chatRememberLinks stand between the word and the fact and are not part of it. Neither is one of
	// chatRememberPointers before a sign or at the end ("remember this: ..."); anywhere else it is a word of the fact
	// ("remember this is my last year").
	chatRememberLinks    = []string{"що", "что", "that", "que", "bahwa", "कि"}
	chatRememberPointers = []string{"це", "это", "this", "isto", "esto", "ceci", "ini", "यह"}
	// chatRememberTalk after the word makes it a reminiscence and not a request.
	chatRememberTalk = []string{"when", "how", "cuando", "cómo", "quand", "comment", "quando", "como", "ketika", "waktu", "जब"}
)

const chatApostrophes = "'’ʼ`´‘"

// chatFactSigns are the signs that may stand around a fact and are not part of it.
const chatFactSigns = ",.:;!?-—–"

// chatCutWords cuts words off the start of text, in any letter case and with or without the text's apostrophes, and
// reports whether they stand there as whole words.
func chatCutWords(text, words string) (string, bool) {
	rest := text
	for _, want := range words {
		r, size := utf8.DecodeRuneInString(rest)
		for size > 0 && strings.ContainsRune(chatApostrophes, r) {
			rest = rest[size:]
			r, size = utf8.DecodeRuneInString(rest)
		}
		if size == 0 || unicode.ToLower(r) != want {
			return text, false
		}
		rest = rest[size:]
	}
	if r, _ := utf8.DecodeRuneInString(rest); rest != "" && (unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r)) {
		return text, false
	}
	return rest, true
}

// chatCutAnyWords is chatCutWords for the first of the list that fits.
func chatCutAnyWords(text string, list []string) (string, bool) {
	for _, words := range list {
		if rest, ok := chatCutWords(text, words); ok {
			return rest, true
		}
	}
	return text, false
}

// chatPhraseOf reads the fixed words at the start of a text that is meant for the bot; polite words may stand before
// them. It is pure.
func chatPhraseOf(text string) chatPhrase {
	for polite := true; polite; {
		text = strings.TrimLeftFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
		text, polite = chatCutAnyWords(text, chatPhraseFillers)
	}
	if rest, ok := chatCutAnyWords(text, chatRememberWords); ok {
		_, order := chatCutAnyWords(text, chatRememberOrders)
		if rest, ok = chatCutNod(rest, order); !ok {
			return chatPhrase{}
		}
		fact := chatRememberFact(rest)
		if _, talk := chatCutAnyWords(fact, chatRememberTalk); talk {
			return chatPhrase{}
		}
		return chatPhrase{kind: chatPhraseRemember, fact: fact}
	}
	if rest, ok := chatCutAnyWords(text, chatQuietWords); ok {
		if span, morning, ok := chatQuietSpan(rest); ok {
			return chatPhrase{kind: chatPhraseQuiet, span: span, morning: morning}
		}
	}
	return chatPhrase{}
}

// chatCutNod judges a question mark at the end of what follows the word: ok is false when it makes a question of the
// text. After an order it does not, and the "..., добре?" it stands in is cut.
func chatCutNod(rest string, order bool) (string, bool) {
	said := strings.TrimRightFunc(rest, func(r rune) bool { return r != '?' && !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	if !strings.HasSuffix(said, "?") {
		return rest, true
	}
	first := strings.TrimLeftFunc(said, func(r rune) bool { return !unicode.IsLetter(r) })
	if _, asks := chatCutAnyWords(first, chatRememberAsks); asks || !order {
		return rest, false
	}
	said = strings.TrimRight(said, "?! ")
	if i := strings.LastIndexAny(said, chatFactSigns); i >= 0 {
		nod := strings.TrimLeftFunc(said[i:], func(r rune) bool { return !unicode.IsLetter(r) })
		if after, ok := chatCutAnyWords(nod, chatPhraseNods); ok && after == "" {
			return said[:i], true
		}
	}
	return rest, true
}

// chatRememberFact is the fact without the signs around it and the linking word before it.
func chatRememberFact(rest string) string {
	isSign := func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(chatFactSigns, r) }
	fact := strings.TrimRight(strings.TrimLeftFunc(rest, isSign), " \t\n,:;-—–")
	cut, ok := chatCutAnyWords(fact, chatRememberLinks)
	if !ok {
		cut, ok = chatCutAnyWords(fact, chatRememberPointers)
		next, _ := utf8.DecodeRuneInString(strings.TrimLeftFunc(cut, unicode.IsSpace))
		ok = ok && (cut == "" || strings.ContainsRune(chatFactSigns, next))
	}
	if ok {
		fact = strings.TrimLeftFunc(cut, isSign)
	}
	return fact
}

// chatPhraseWatch answers a message that asks the bot for something in the fixed words, and reports whether it did. A
// forwarded text and one moderation is removing never ask. It asks no provider.
func chatPhraseWatch(b *gotgbot.Bot, ctx *ext.Context, userID int64) bool {
	msg := ctx.EffectiveMessage
	if msg.ForwardOrigin != nil || updateRemovedByModeration(ctx) {
		return false
	}
	phrase, ok := chatPhraseAsked(b, ctx, userID)
	if !ok {
		return false
	}
	if phrase.kind == chatPhraseQuiet {
		return chatQuietAsked(b, msg, userID, phrase)
	}
	return chatRememberAsked(b, msg, userID, phrase.fact)
}

// chatPhraseAsked finds the words in a message meant for the bot, at its start or after the bot's name. The name alone
// makes a message the bot's where it answers to one. A message without the words costs no read.
func chatPhraseAsked(b *gotgbot.Bot, ctx *ext.Context, userID int64) (chatPhrase, bool) {
	msg, chat := ctx.EffectiveMessage, ctx.EffectiveChat
	text := chatprompt.StripMention(chatMessageText(msg), b.Username)
	if phrase := chatPhraseOf(text); phrase.kind != chatPhraseNone {
		return chatPhraseMeant(b, ctx, userID, phrase, false)
	}
	if !chatHoldsPhraseWord(text) {
		return chatPhrase{}, false
	}
	pres, err := presenceSettingsOnce(ctx, chat.Id, chatWatchTimeout)
	if err != nil {
		return chatPhrase{}, false
	}
	stripped, named := chatprompt.ParseVocativePrefix(text, b.FirstName, pres.BotNameList()...)
	phrase := chatPhraseOf(stripped)
	if !named || phrase.kind == chatPhraseNone {
		return chatPhrase{}, false
	}
	return chatPhraseMeant(b, ctx, userID, phrase, pres.VocativeEnabled && !presenceIsStaffGroupMemo(ctx, chat.Id))
}

// chatPhraseMeant reports whether the words are meant for the bot: called by its name, addressed in another way, or a
// "be quiet" in open follow-on talk, which it marks.
func chatPhraseMeant(b *gotgbot.Bot, ctx *ext.Context, userID int64, phrase chatPhrase, called bool) (chatPhrase, bool) {
	if called || chatPhraseForBot(b, ctx.EffectiveMessage, userID) {
		return phrase, true
	}
	phrase.inTalk = chatQuietInTalk(b, ctx, userID, phrase)
	return phrase, phrase.inTalk
}

// chatPhraseForBot reports whether the message mentions the bot or replies to a line of the companion, one that opens no
// conversation such as a birthday greeting included, or is the next message of a member the bot is listening to.
func chatPhraseForBot(b *gotgbot.Bot, msg *gotgbot.Message, userID int64) bool {
	if addressed, _ := chatAddressed(b, msg); addressed {
		return true
	}
	if reply := extraction.ReplyTarget(msg); reply != nil && reply.From != nil && reply.From.Id == b.Id &&
		chatIsLine(chatRedisClient(), msg.Chat.Id, reply.MessageId) {
		return true
	}
	key := chatBurstKey{chatTopic{msg.Chat.Id, chatMessageThreadID(msg)}, userID}
	return chatBurstIsOpen(key) && !chatReplyTargetsSomebodyElse(msg, b.Id, userID)
}

// chatQuietInTalk reports whether a "be quiet" with no address stands in follow-on talk that is open in its topic: the
// bot listens to everybody there, so it is the one meant. A "remember ..." needs an address there as well.
func chatQuietInTalk(b *gotgbot.Bot, ctx *ext.Context, userID int64, phrase chatPhrase) bool {
	msg, chatID := ctx.EffectiveMessage, ctx.EffectiveChat.Id
	if phrase.kind != chatPhraseQuiet || chatIsStaleMessage(msg) || chatReplyTargetsSomebodyElse(msg, b.Id, userID) || presenceIsStaffGroupMemo(ctx, chatID) {
		return false
	}
	pres, err := presenceSettingsOnce(ctx, chatID, chatWatchTimeout)
	return err == nil && pres.ActiveFloor && chatActiveFloorOpen(context.Background(), chatRedisClient(), chatID, chatMessageThreadID(msg))
}

// chatPhraseNameWords is how many words a name before the fixed words may have; chosen by the author, not measured.
const chatPhraseNameWords = 6

// chatHoldsPhraseWord reports whether the fixed words follow the first words of the text, where a name would stand.
func chatHoldsPhraseWord(text string) bool {
	rest := text
	for range chatPhraseNameWords {
		i := strings.IndexFunc(rest, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r)
		})
		if i < 0 {
			return false
		}
		_, size := utf8.DecodeRuneInString(rest[i:])
		rest = rest[i+size:]
		if _, ok := chatCutAnyWords(rest, chatRememberWords); ok {
			return true
		}
		if _, ok := chatCutAnyWords(rest, chatQuietWords); ok {
			return true
		}
	}
	return false
}
