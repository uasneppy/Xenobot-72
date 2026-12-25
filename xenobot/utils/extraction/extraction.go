package extraction

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	log "github.com/sirupsen/logrus"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/google/uuid"

	"github.com/uasneppy/Xenobot-72/xenobot/db/channels"
	"github.com/uasneppy/Xenobot-72/xenobot/db/lang"
	"github.com/uasneppy/Xenobot-72/xenobot/db/user"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chat_status"
)

var (
	errNoTimeSpecified   = errors.New("no time specified")
	errInvalidTimeAmount = errors.New("invalid time amount")
	errInvalidTimeType   = errors.New("invalid time type")
	errTimeLimitExceeded = errors.New("time limit exceeded")
)

var quotedTextRegex = regexp.MustCompile(`(?s)(\s+)?"(.*?)"\s?(.*)?`)

const (
	minTemporaryDurationSeconds int64 = 30
	maxTemporaryDurationSeconds int64 = 366 * 24 * 60 * 60
)

func TemporaryUntilDate(now, durationSeconds int64) (int64, bool) {
	if durationSeconds < minTemporaryDurationSeconds ||
		durationSeconds > maxTemporaryDurationSeconds ||
		now > math.MaxInt64-durationSeconds {
		return 0, false
	}
	return now + durationSeconds, true
}

// DurationSpec is a parsed m/h/d/w duration token.
type DurationSpec struct {
	Amount  int64
	Unit    byte
	Seconds int64
}

var (
	// ErrDurationInvalid means a duration token has an amount of zero.
	ErrDurationInvalid = errors.New("invalid duration")
	// ErrDurationTooLong means a duration token is longer than 366 days, or too
	// large to represent.
	ErrDurationTooLong = errors.New("duration longer than 366 days")
)

// ParseDurationToken reads one duration token of the form <digits><m|h|d|w>, all
// lowercase, the same grammar the per-group /tban and /tmute use. matched is false
// for anything else ("2D", "12", "-1d", "1.5d", ""), so a caller can treat that
// word as plain text.
//
// For a matched token err says whether it is usable: ErrDurationInvalid for an
// amount of zero, ErrDurationTooLong when it is above 366 days or too large to
// represent (Amount and Unit are still set when they could be read, so a caller
// can show what was typed). It never replies and never reads the clock.
func ParseDurationToken(token string) (spec DurationSpec, matched bool, err error) {
	if len(token) < 2 {
		return DurationSpec{}, false, nil
	}
	digits, unit := token[:len(token)-1], token[len(token)-1]
	var multiplier int64
	switch unit {
	case 'm':
		multiplier = 60
	case 'h':
		multiplier = 60 * 60
	case 'd':
		multiplier = 24 * 60 * 60
	case 'w':
		multiplier = 7 * 24 * 60 * 60
	default:
		return DurationSpec{}, false, nil
	}
	for i := 0; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return DurationSpec{}, false, nil
		}
	}

	spec.Unit = unit
	amount, perr := strconv.ParseInt(digits, 10, 64)
	if perr != nil {
		// Only digits were checked above, so the only failure is a range error.
		return spec, true, ErrDurationTooLong
	}
	spec.Amount = amount
	if amount == 0 {
		return spec, true, ErrDurationInvalid
	}
	if amount > math.MaxInt64/multiplier {
		return spec, true, ErrDurationTooLong
	}
	spec.Seconds = amount * multiplier
	if spec.Seconds > maxTemporaryDurationSeconds {
		return spec, true, ErrDurationTooLong
	}
	return spec, true, nil
}

func ExtractChat(b *gotgbot.Bot, ctx *ext.Context) *gotgbot.Chat {
	msg := ctx.EffectiveMessage
	args := ctx.Args()[1:]
	if len(args) != 0 {
		if chatId, err := strconv.ParseInt(args[0], 10, 64); err == nil {
			chat, err := b.GetChat(chatId, nil)
			if err != nil {
				tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
				text, _ := tr.GetString("extraction_chat_not_found")
				_, err := msg.Reply(b, text, nil)
				if err != nil {
					log.Error(err)
					return nil
				}
				return nil
			}
			_chat := chat.ToChat()
			return &_chat
		} else {
			chat, err := chat_status.GetChat(b, args[0])
			if err != nil {
				tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
				text, _ := tr.GetString("extraction_chat_not_found")
				_, err := msg.Reply(b, text, nil)
				if err != nil {
					log.Error(err)
					return nil
				}
				return nil
			}
			return chat
		}
	}
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
	text, _ := tr.GetString("extraction_need_chat_id")
	_, err := msg.Reply(b, text, nil)
	if err != nil {
		log.Error(err)
		return nil
	}
	return nil
}

func ExtractUser(b *gotgbot.Bot, ctx *ext.Context) int64 {
	userId, _ := ExtractUserAndText(b, ctx)
	return userId
}

func ExtractUserAndText(b *gotgbot.Bot, ctx *ext.Context) (int64, string) {
	msg := ctx.EffectiveMessage
	args := ctx.Args()
	prevMessage := ReplyTarget(msg)

	// The text or, for a media message, the caption: the same text gotgbot's
	// matcher and ctx.Args read.
	fullText := msg.GetText()
	_, textToParse := splitFirstField(fullText)
	if textToParse == "" {
		return IdFromReply(msg)
	}

	hasArgs := len(args) >= 2

	trimTextNewline := func(str string) string {
		return strings.Trim(str, "\n")
	}

	text := ""

	var userId int64
	accepted := make(map[string]struct{})
	accepted["text_mention"] = struct{}{}

	entities := msg.ParseEntityTypes(accepted)
	if msg.Text == "" {
		entities = msg.ParseCaptionEntityTypes(accepted)
	}

	var ent *gotgbot.ParsedMessageEntity
	isId := false
	if len(entities) > 0 {
		ent = &entities[0]
	} else {
		ent = nil
	}

	if entities != nil && ent != nil && int(ent.Offset) == (len(fullText)-len(textToParse)) {
		ent = &entities[0]
		userId = ent.User.Id
		text = fullText[ent.Offset+ent.Length:]
	} else if hasArgs && args[1][0] == '@' {
		user := args[1]
		userId = GetUserId(b, user)
		if userId == 0 {
			tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
			text, _ := tr.GetString("extraction_user_not_found")
			_, err := msg.Reply(b, text, nil)
			if err != nil {
				log.Errorf("[Extraction] Failed to reply with user not found: %v", err)
			}
			return -1, ""
		}
		_, text = splitFirstField(textToParse)
	} else if hasArgs {
		isId = true
		if chatId, err := strconv.ParseInt(args[1], 10, 64); err != nil || !chat_status.IsChannelId(chatId) {
			for _, arg := range args[1] {
				if unicode.IsDigit(arg) {
					continue
				}
				isId = false
				break
			}
		}
		if isId {
			userId, _ = strconv.ParseInt(args[1], 10, 64)
			_, text = splitFirstField(textToParse)
		}
	}
	// An explicit target (a text_mention at the argument, an @username or a
	// numeric ID) always beats the reply: the reply is the fallback only when
	// the first argument named nobody, and the whole argument is then the text.
	explicitUser := userId != 0
	if !isId && !explicitUser && prevMessage != nil && hasArgs {
		_, parseErr := uuid.Parse(args[1])
		userId, text = IdFromReply(msg)
		if parseErr == nil {
			return userId, trimTextNewline(text)
		}
	} else if !isId && hasArgs {
		_, parseErr := uuid.Parse(args[1])
		if parseErr == nil {
			return userId, trimTextNewline(text)
		}
	}

	if userId == 0 {
		return 0, ""
	}

	return userId, trimTextNewline(text)
}

func GetUserId(b *gotgbot.Bot, username string) int64 {
	username = strings.TrimPrefix(username, "@")

	if len(username) < 5 {
		return 0
	}

	user := user.GetUserIdByUserName(username)
	if user != 0 {
		return user
	}

	channel := channels.GetChannelIdByUserName(username)
	if channel != 0 {
		return channel
	}

	chat, err := chat_status.GetChat(b, "@"+username)
	if err != nil {
		log.Debugf("[Extraction] Failed to get a user by username from the Telegram API: %v", err)
		return 0
	}

	userId := chat.Id

	log.Debugf("[Extraction] Found user %d by username via the Telegram API", userId)

	return userId
}

// ConfirmUsername asks Telegram whether userID, resolved from the @username of the command, still has
// that name, and tells the sender when it does not or when Telegram does not answer. A command that
// grants a role, punishes or restores calls it, because the stored name can be a previous holder's. A
// target given by reply, mention or ID needs no proof.
func ConfirmUsername(b *gotgbot.Bot, ctx *ext.Context, userID int64) bool {
	_, ok := ConfirmUsernameChat(b, ctx, userID)
	return ok
}

// ConfirmUsernameChat is ConfirmUsername that also hands back the getChat answer it judged, so a caller
// that needs the target's names asks once. The answer is nil when no proof was needed.
func ConfirmUsernameChat(b *gotgbot.Bot, ctx *ext.Context, userID int64) (*gotgbot.ChatFullInfo, bool) {
	msg := ctx.EffectiveMessage
	args := ctx.Args()
	if msg == nil || len(args) < 2 || !strings.HasPrefix(args[1], "@") {
		return nil, true
	}
	for _, ent := range append(append([]gotgbot.MessageEntity(nil), msg.Entities...), msg.CaptionEntities...) {
		if ent.Type == "text_mention" && ent.User != nil && ent.User.Id == userID {
			return nil, true
		}
	}
	name := strings.TrimPrefix(args[1], "@")
	chat, err := b.GetChat(userID, nil)
	if err == nil && chat != nil {
		if strings.EqualFold(chat.Username, name) {
			return chat, true
		}
		for _, active := range chat.ActiveUsernames {
			if strings.EqualFold(active, name) {
				return chat, true
			}
		}
	} else {
		log.Debugf("[Extraction] ConfirmUsername: getChat of %d failed: %v", userID, err)
	}
	tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
	text, _ := tr.GetString("extraction_username_unconfirmed")
	if _, err := msg.Reply(b, text, nil); err != nil {
		log.Errorf("[Extraction] Failed to reply with username not confirmed: %v", err)
	}
	return nil, false
}

func GetUserInfo(userId int64) (username, name string, found bool) {
	username, name, found = user.GetUserInfoById(userId)
	if found {
		return username, name, found
	}

	username, name, found = channels.GetChannelInfoById(userId)
	if found {
		return username, name, found
	}

	return "", "", false
}

// ReplyTarget returns the message m explicitly replies to, or nil. In a forum
// supergroup Telegram sets reply_to_message to the topic's forum_topic_created
// service message on every topic message that is not an explicit reply, so that
// message, and a topic message's own thread root, are never a reply: reading them
// would act on the topic's creator or purge across topics. Outside a forum a reply
// thread's ID equals its root's ID too, and replying to that root is a real reply,
// which is why the thread comparison needs IsTopicMessage.
func ReplyTarget(m *gotgbot.Message) *gotgbot.Message {
	if m == nil || m.ReplyToMessage == nil {
		return nil
	}
	reply := m.ReplyToMessage
	if reply.ForumTopicCreated != nil {
		return nil
	}
	if m.IsTopicMessage && m.MessageThreadId != 0 && m.MessageThreadId == reply.MessageId {
		return nil
	}
	return reply
}

func IdFromReply(m *gotgbot.Message) (int64, string) {
	prevMessage := ReplyTarget(m)

	var userId int64

	if prevMessage == nil {
		return 0, ""
	}

	replySender := prevMessage.GetSender()
	if replySender == nil {
		return 0, ""
	}
	userId = replySender.Id()

	_, rest := splitFirstField(m.GetText())
	return userId, rest
}

// splitFirstField splits s at its first run of Unicode white space after the
// first field: first is that field, rest is everything after the run, with its
// own inner white space intact. Leading white space of s is skipped.
func splitFirstField(s string) (first, rest string) {
	s = strings.TrimLeftFunc(s, unicode.IsSpace)
	end := strings.IndexFunc(s, unicode.IsSpace)
	if end < 0 {
		return s, ""
	}
	return s[:end], strings.TrimLeftFunc(s[end:], unicode.IsSpace)
}

// ExtractQuotes reads the name at the start of sentence. With matchQuotes, a sentence that opens with a double
// quote gives the text between the first pair of quotes (nothing when the quote is never closed). Otherwise,
// with matchWord, it gives the first word: everything up to the first Unicode white space, in any script and
// with any punctuation, after leading white space is skipped. afterWord is what follows the name.
func ExtractQuotes(sentence string, matchQuotes, matchWord bool) (inQuotes, afterWord string) {
	if len(sentence) == 0 {
		return
	}

	if sentence[0] == '"' && matchQuotes {
		if pat := quotedTextRegex.FindStringSubmatch(sentence); pat != nil {
			inQuotes, afterWord = pat[2], pat[3]
			return
		}
	} else if matchWord {
		return splitFirstField(sentence)
	}

	return
}

func ExtractTime(b *gotgbot.Bot, ctx *ext.Context, inputVal string) (banTime int64, timeStr, reason string) {
	msg := ctx.EffectiveMessage
	timeNow := time.Now().Unix()

	banTime, timeStr, reason, err := parseTemporaryDuration(inputVal, timeNow)
	if err == nil {
		return banTime, timeStr, reason
	}

	switch {
	case errors.Is(err, errNoTimeSpecified):
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("extraction_no_time_specified")
		_, err := msg.Reply(b, text, nil)
		if err != nil {
			log.Errorf("[Extraction] Failed to reply with no time specified: %v", err)
		}
		return -1, "", ""
	case errors.Is(err, errInvalidTimeAmount):
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("extraction_invalid_time_amount")
		_, err := msg.Reply(b, text, nil)
		if err != nil {
			log.Errorf("[Extraction] Failed to reply with invalid time amount: %v", err)
		}
		return -1, "", ""
	case errors.Is(err, errTimeLimitExceeded):
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("extraction_time_limit_exceeded")
		_, err := msg.Reply(b, text, nil)
		if err != nil {
			log.Errorf("[Extraction] Failed to reply with time limit exceeded: %v", err)
		}
		return -1, "", ""
	default:
		timeVal := ""
		if args := strings.Fields(inputVal); len(args) > 0 {
			timeVal = args[0]
		}
		tr := i18n.MustNewTranslator(lang.GetLanguage(ctx))
		text, _ := tr.GetString("extraction_invalid_time_type", i18n.TranslationParams{"0": timeVal})
		_, err := msg.Reply(b, text, nil)
		if err != nil {
			log.Errorf("[Extraction] Failed to reply with invalid time type: %v", err)
		}
		return -1, "", ""
	}
}

func parseTemporaryDuration(inputVal string, now int64) (banTime int64, timeStr, reason string, err error) {
	args := strings.Fields(inputVal)
	if len(args) == 0 {
		return -1, "", "", errNoTimeSpecified
	}

	timeVal := args[0]
	if len(args) >= 2 {
		reason = strings.Join(args[1:], " ")
	}

	lastChar := timeVal[len(timeVal)-1]
	if lastChar != 'm' && lastChar != 'h' && lastChar != 'd' && lastChar != 'w' {
		return -1, "", "", errInvalidTimeType
	}

	timeNum, err := strconv.ParseInt(timeVal[:len(timeVal)-1], 10, 64)
	if err != nil || timeNum <= 0 {
		return -1, "", "", errInvalidTimeAmount
	}

	var multiplier int64
	var unitName string
	switch lastChar {
	case 'm':
		multiplier = 60
		unitName = "minutes"
	case 'h':
		multiplier = 60 * 60
		unitName = "hours"
	case 'd':
		multiplier = 24 * 60 * 60
		unitName = "days"
	case 'w':
		multiplier = 7 * 24 * 60 * 60
		unitName = "weeks"
	}

	if timeNum > math.MaxInt64/multiplier {
		return -1, "", "", errTimeLimitExceeded
	}

	banTime, ok := TemporaryUntilDate(now, timeNum*multiplier)
	if !ok {
		return -1, "", "", errTimeLimitExceeded
	}

	timeStr = fmt.Sprintf("%d %s", timeNum, unitName)
	return banTime, timeStr, reason, nil
}
