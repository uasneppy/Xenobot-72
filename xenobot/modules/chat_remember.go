package modules

import (
	"cmp"
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/membermem"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// "Remember this" (phases 57-60). /remember and an addressed "remember ..." save the member's own words to their
// notes of this group, with no model in between, and the answer says what really happened. The notes are the ones
// the memory writer keeps (chat_memory.go): seen only by their member, in /memories, and used only when the bot
// answers them.

// chatNotePin begins a note the member asked for. The memory writer may reword, drop or crowd out its own notes,
// never these (chatMemoryKeepPinned); only the member removes one.
const chatNotePin = "📌 "

// chatRememberAttempts is how often a save is tried when the notes change under it.
const chatRememberAttempts = 3

// rememberCommand answers /remember <fact>. Anonymous admins, channels, bots and members the owner does not let talk
// to the bot get nothing, as for /ask.
func (moduleStruct) rememberCommand(c *helpers.CommandContext) error {
	userID, ok := raidFloodSenderCounts(c.Bot, c.Ctx)
	if !ok || c.User.IsBot {
		return ext.EndGroups
	}
	ctx, cancel := context.WithTimeout(context.Background(), chatWatchTimeout)
	defer cancel()
	key := "remember_failed"
	if conv, err := chatSettingsLookup(ctx, c.Chat.Id); err == nil {
		if conv.Enabled && !chatAudienceAllows(ctx, c.Bot, conv.Audience, c.Chat.Id, userID) {
			return ext.EndGroups
		}
		key = chatRememberSave(c.Chat.Id, userID, c.Msg.Date, chatRememberFact(chatCommandArgument(chatMessageText(c.Msg))))
	}
	if _, err := c.Msg.Reply(c.Bot, chatRememberText(c.Chat.Id, key), nil); err != nil {
		log.WithField("chat_id", c.Chat.Id).Debugf("[Chat] the /remember answer could not be sent: %s", chatSendErrClass(err))
	}
	return ext.EndGroups
}

// chatRememberAsked answers an addressed "remember ..." where the member may talk to the bot; elsewhere the message
// goes on as any other and gets nothing.
func chatRememberAsked(b *gotgbot.Bot, msg *gotgbot.Message, userID int64, fact string) bool {
	if gate, _, _ := chatAccept(b, msg.Chat.Id, userID); gate != chatGateOpen {
		return false
	}
	key := chatRememberSave(msg.Chat.Id, userID, msg.Date, fact)
	chatBurstDrop(chatBurstKey{chatTopic{msg.Chat.Id, chatMessageThreadID(msg)}, userID}, true) // "@bot", then the fact
	chatPhraseAnswer(b, msg, userID, chatRememberText(msg.Chat.Id, key))
	return true
}

// chatRememberText is an answer in the group's language, plain text.
func chatRememberText(chatID int64, key string) string {
	return chatCannedTextWith(chatID, key, i18n.TranslationParams{
		"max": strconv.Itoa(chatRememberMaxRunes), "count": strconv.Itoa(membermem.MaxNotes),
	})
}

// chatRememberMaxRunes is the longest fact: a note with its pin.
var chatRememberMaxRunes = membermem.MaxNoteRunes - utf8.RuneCountInString(chatNotePin)

// The numbers a member may put into a fact on purpose: a time (9:00, 18.30), a date (12.10.1999, 1999-10-12, 31/12, a
// month before the day only with slashes) and a year, alone or one after another ("9:00-18:00", "12.10.1999 18:30").
// Everything else may be a phone number, also one written with dots or dashes. chatFactSure is a word that can be
// nothing but a time or a date, a colon or a whole year in it, whatever numbers stand beside it.
var (
	chatFactNumbers             = regexp.MustCompile(`\d(?:[\s.:/()+\-–—]*\d)*`)
	chatFactTimes, chatFactSure = func() (times, sure *regexp.Regexp) {
		const (
			hour, minute     = `(?:[01]?\d|2[0-3])`, `[0-5]\d`
			day, month, year = `(?:0?[1-9]|[12]\d|3[01])`, `(?:0?[1-9]|1[0-2])`, `(?:19|20)\d\d`
			whole            = day + `[./]` + month + `[./]` + year + `|` + day + `-` + month + `-` + year +
				`|` + month + `/` + day + `/` + year + `|` + year + `[-./]` + month + `[-./]` + day
			short  = day + `[./]` + month + `(?:[./]\d\d)?|` + month + `/` + day + `|` + year
			some   = `(?:` + hour + `[:.]` + minute + `|` + whole + `|` + short + `)`
			surely = `(?:` + hour + `:` + minute + `|` + whole + `)`
		)
		return regexp.MustCompile(`^` + some + `(?:(?:\s+|\s*[-–—]\s*)` + some + `)*$`),
			regexp.MustCompile(`^\D*` + surely + `(?:[-–—]` + surely + `)*\D*$`)
	}()
)

// chatFactDigits counts the digits of a fact that may belong to a phone number.
func chatFactDigits(fact string) int {
	words := strings.FieldsFunc(fact, func(r rune) bool { return unicode.IsSpace(r) || r == '(' || r == ')' })
	words = slices.DeleteFunc(words, chatFactSure.MatchString)
	digits := 0
	for _, number := range chatFactNumbers.FindAllString(strings.Join(words, " "), -1) {
		if !chatFactTimes.MatchString(number) {
			digits += len(chatMemoryDigits.FindAllString(number, -1))
		}
	}
	return digits
}

// chatRememberSave saves one fact to the member's own notes and returns the key of the answer that is true: saved,
// or why not. Anything that cannot be read saves nothing.
func chatRememberSave(chatID, userID, sentAt int64, fact string) string {
	fact = membermem.Clean(fact)
	if fact == "" {
		return "remember_usage"
	}
	ctx, cancel := context.WithTimeout(context.Background(), chatForgetTimeout)
	defer cancel()
	conv, err := chatMemorySettingsFresh(ctx, chatID)
	switch {
	case err != nil:
		return "remember_failed"
	case !conv.Enabled || !conv.MemoriesEnabled || !chatAnyProviderConfigured() || presenceIsStaffGroup(chatID):
		return "remember_off"
	case utf8.RuneCountInString(fact) > chatRememberMaxRunes:
		return "remember_too_long"
	case !chatMemoryAcceptsNote(fact, chatFactDigits(fact)):
		return "remember_refused"
	}
	// A /forgetme sent after this message wins, whichever of the two is handled first.
	task := chatMemoryTask{chatID: chatID, userID: userID, sentAt: sentAt}
	client := chatRedisClient()
	if chatMemoryForgotten(ctx, client, task) {
		return "remember_failed"
	}
	key := chatRememberStore(ctx, chatID, userID, fact)
	if key == "remember_saved" && chatMemoryUndoIfForgotten(ctx, client, task) {
		return "remember_failed"
	}
	return key
}

// chatRememberStore adds the pinned note to the member's list while it still is the list just read.
func chatRememberStore(ctx context.Context, chatID, userID int64, fact string) string {
	fields := log.Fields{"chat_id": chatID, "user_id": userID}
	note := chatNotePin + fact
	for range chatRememberAttempts {
		existing, err := membermem.Get(ctx, chatID, userID)
		if err != nil {
			log.WithFields(fields).Warn("[Chat] the member notes could not be read to add one")
			return "remember_failed"
		}
		// The same fact is one note, whoever wrote it before.
		notes := slices.DeleteFunc(slices.Clone(existing), func(n string) bool { return chatNoteSays(n, fact) })
		if len(notes) >= membermem.MaxNotes {
			return "remember_full"
		}
		saved, err := membermem.ReplaceIf(ctx, chatID, userID, existing, append(notes, note))
		if err != nil {
			log.WithFields(fields).Warn("[Chat] a note the member asked for could not be written")
			return "remember_failed"
		}
		if saved {
			return "remember_saved"
		}
	}
	return "remember_failed"
}

// chatNoteSays reports whether a note, pinned or not, is the fact.
func chatNoteSays(note, fact string) bool {
	return strings.EqualFold(strings.TrimPrefix(note, chatNotePin), fact)
}

// chatMemoryKeepPinned puts the notes the member asked for back into the writer's answer, last and unchanged, in
// place of its copies of them. When the list is full, the writer's own notes give way.
func chatMemoryKeepPinned(existing, answer []string) []string {
	isPinned := func(note string) bool { return strings.HasPrefix(note, chatNotePin) }
	pinned := slices.DeleteFunc(slices.Clone(existing), func(n string) bool { return !isPinned(n) })
	notes := slices.DeleteFunc(slices.Clone(answer), func(n string) bool {
		return isPinned(n) || slices.ContainsFunc(pinned, func(p string) bool { return chatNoteSays(p, n) })
	})
	return append(notes[:min(len(notes), membermem.MaxNotes-len(pinned))], pinned...)
}

// chatPhraseTimeout bounds the answer to an addressed phrase, which is sent inside the update as a command's is.
const chatPhraseTimeout = 10 * time.Second

// chatPhraseAnswer replies to an addressed phrase. Where conversations are on the two lines join the transcript, so
// the bot knows afterwards what was asked and what it said.
func chatPhraseAnswer(b *gotgbot.Bot, msg *gotgbot.Message, userID int64, text string) {
	fields := log.Fields{"chat_id": msg.Chat.Id, "user_id": userID}
	if text == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), chatPhraseTimeout)
	defer cancel()
	job := chatJobOf(b, msg, userID, "")
	sent, err := chatSendReply(ctx, b, job, text)
	if err != nil {
		log.WithFields(fields).Debugf("[Chat] the answer to a phrase could not be sent: %s", chatSendErrClass(err))
		return
	}
	client := chatRedisClient()
	defer chatRememberLine(client, job.chatID, sent, chatOwnLine{UserID: userID})
	conv, err := chatSettingsLookup(ctx, job.chatID)
	if client == nil || err != nil || !conv.Enabled {
		return
	}
	now := time.Now().Unix()
	err = chatRecordExchangeThread(client, job.chatID, job.threadID,
		chatHistoryEntry{
			UserID: userID, Name: job.turn.Name, Text: job.turn.Text, MessageID: job.messageID, ReplyTo: job.quotedMessageID,
			At: cmp.Or(job.sentAt, now),
		},
		chatHistoryEntry{Text: text, MessageID: sent.MessageId, ReplyTo: job.messageID, At: now})
	if err != nil {
		log.WithFields(fields).Debugf("[Chat] the answer to a phrase could not be recorded: %s", chatRedisErrClass(err))
	}
}
