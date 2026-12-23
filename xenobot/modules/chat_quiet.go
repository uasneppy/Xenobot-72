package modules

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/redis/go-redis/v9"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/extraction"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/helpers"
)

// Quiet (phases 57-60). An admin's /quiet or addressed "be quiet" stops everything the companion starts by itself
// until a time: chime-ins, its own reactions, follow-on talk nobody addressed to it, the daily lines, the digest,
// greetings, follow-ups (which wait) and stickers of its own accord. What people ask it for still works. Every such
// lane asks presenceHushed, once before it starts and once more right before it speaks.

// The times an admin may ask for; chosen by the author, not measured.
const (
	chatQuietMaxDays = 7
	chatQuietDefault = 12 * time.Hour
	chatQuietMin     = time.Minute
	chatQuietMax     = chatQuietMaxDays * 24 * time.Hour
)

// quietDesc is /quiet. Its authority is /judge's and /reboot's: a live getChatMember, with the proof prompt for an
// anonymous admin.
var quietDesc = helpers.CommandDescriptor{
	Name:        "quiet",
	Disableable: true,
	RequiredChecks: []helpers.CheckFunc{
		helpers.CheckDisabled("quiet"), helpers.RequireGroup(), requireLockdownAuthority(false),
	},
}

func init() {
	RegisterAnonymousAdminHandler("quiet", anonPipelineHandler(quietDesc, quietAnon))
}

// The words are lower case and hold no apostrophe (chatCutWords skips those of the text).
var (
	chatQuietWords = []string{
		"помовчи", "помовч", "мовчи", "замовкни", "помолчи", "замолчи", "молчи", "be quiet", "hush", "cállate", "silencio",
		"tais-toi", "silence", "cala-te", "fica quieto", "silêncio", "diamlah", "diam", "चुप रहो", "चुप",
	}
	// chatPhraseFillers may stand before the words of a phrase, and beside the words and the time of this one.
	chatPhraseFillers = []string{
		"будь", "ласка", "трохи", "зараз", "вже", "на", "пожалуйста", "немного", "сейчас", "уже",
		"please", "just", "for", "now", "a", "an", "bit",
		"por", "favor", "un", "poco", "durante", "ahora", "s", "il", "te", "plaît", "peu", "pendant", "um", "pouco", "agora",
		"tolong", "dulu", "sebentar", "selama", "कृपया", "थोड़ा", "अभी",
	}
	// chatQuietUnits are the short forms of a unit of time and how its words begin, longest unit first ("minggu" is a
	// week, not a minute).
	chatQuietUnits = []struct {
		unit            string
		short, prefixes []string
	}{
		{"w", []string{"w"}, []string{"тиж", "нед", "week", "seman", "semaine", "minggu", "हफ़्त", "हफ्त"}},
		{"d", []string{"d", "д", "j"}, []string{"дн", "ден", "доб", "day", "día", "dia", "jour", "hari", "दिन"}},
		{"h", []string{"h", "г", "ч"}, []string{"год", "час", "hour", "hr", "hora", "heure", "jam", "घंट"}},
		{"m", []string{"m", "м"}, []string{"хв", "мин", "min", "menit", "मिनट"}},
	}
)

// chatQuietNow is the clock of the quiet time. A variable only so a test can move it.
var chatQuietNow = time.Now

// chatQuietKey holds the unix second at which the group's quiet time ends (or ended).
func chatQuietKey(chatID int64) string { return presenceChatTag(chatID) + "quiet" }

// chatQuietSet stores the end of the quiet time. The key outlives it by the days a follow-up stays askable, so one
// that waited is still asked (followupRun.checkOverdue), and then expires by itself.
func chatQuietSet(ctx context.Context, chatID int64, end time.Time) error {
	client := presenceRedisClient()
	if client == nil {
		return errors.New("no redis")
	}
	setCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	life := max(end.Sub(chatQuietNow()), 0) + time.Duration(followupOverdueDays+1)*24*time.Hour
	return client.Set(setCtx, chatQuietKey(chatID), end.Unix(), life).Err()
}

// chatQuietEnd reads when the group's last quiet time ends or ended, the zero time when there was none. Without a
// Redis client none can have been set.
func chatQuietEnd(ctx context.Context, chatID int64) (time.Time, error) {
	client := presenceRedisClient()
	if client == nil {
		return time.Time{}, nil
	}
	getCtx, cancel := context.WithTimeout(ctx, chatRedisTimeout)
	defer cancel()
	end, err := client.Get(getCtx, chatQuietKey(chatID)).Int64()
	if errors.Is(err, redis.Nil) {
		return time.Time{}, nil
	}
	return time.Unix(end, 0), err
}

// chatIsQuiet reports whether an admin asked for quiet that has not ended. An answer that cannot be read is quiet.
func chatIsQuiet(chatID int64) bool {
	end, err := chatQuietEnd(context.Background(), chatID)
	if err != nil {
		log.WithField("chat_id", chatID).Debugf("[Presence] the quiet time could not be read, staying quiet: %s", chatRedisErrClass(err))
		return true
	}
	return chatQuietNow().Before(end)
}

// presenceHushed is the one check of everything the companion starts by itself: quiet, or a lockdown. Both count as
// "yes" when they cannot be read.
func presenceHushed(chatID int64) bool { return chatIsQuiet(chatID) || presenceIsLockedDown(chatID) }

// quietCommand answers /quiet [duration|off].
func (moduleStruct) quietCommand(c *helpers.CommandContext) error {
	text := ""
	switch args := strings.Fields(strings.ToLower(chatCommandArgument(chatMessageText(c.Msg)))); {
	case len(args) == 0:
		text = chatQuietStart(c.Chat.Id, chatQuietDefault)
	case len(args) == 1 && args[0] == "off":
		text = chatQuietStop(c.Chat.Id)
	case len(args) == 1:
		span, ok := chatQuietTime(args[0])
		if !ok {
			span = -1
		}
		text = chatQuietStart(c.Chat.Id, span)
	default:
		text = chatCannedText(c.Chat.Id, "quiet_usage")
	}
	if _, err := c.Msg.Reply(c.Bot, text, nil); err != nil {
		log.WithField("chat_id", c.Chat.Id).Debugf("[Presence] the /quiet answer could not be sent: %s", chatSendErrClass(err))
	}
	return ext.EndGroups
}

// quietAnon is the re-entry of /quiet after an anonymous admin's proof tap.
func quietAnon(b *gotgbot.Bot, ctx *ext.Context) error {
	c, err := helpers.BuildCommandContext(b, ctx)
	if err != nil {
		return ext.EndGroups
	}
	return presenceModule.quietCommand(c)
}

// chatQuietStart begins the quiet time and returns the answer, which names its end in the group's zone. A span out of
// bounds gets the usage.
func chatQuietStart(chatID int64, span time.Duration) string {
	if span < chatQuietMin || span > chatQuietMax {
		return chatCannedText(chatID, "quiet_usage")
	}
	ctx := context.Background()
	end := chatQuietNow().Add(span)
	if err := chatQuietSet(ctx, chatID, end); err != nil {
		return chatQuietFailed(chatID, err)
	}
	return chatCannedTextWith(chatID, "quiet_on", i18n.TranslationParams{
		"time": formatChatTime(end, chatClock(ctx, chatID), "02.01.2006 15:04"),
	})
}

// chatQuietStop ends the quiet time now.
func chatQuietStop(chatID int64) string {
	ctx := context.Background()
	end, err := chatQuietEnd(ctx, chatID)
	now := chatQuietNow()
	if err == nil && (presenceRedisClient() == nil || now.Before(end)) {
		err = chatQuietSet(ctx, chatID, now)
	}
	if err != nil {
		return chatQuietFailed(chatID, err)
	}
	return chatCannedText(chatID, "quiet_off")
}

func chatQuietFailed(chatID int64, err error) string {
	log.WithField("chat_id", chatID).Warnf("[Presence] the quiet time could not be stored: %s", chatRedisErrClass(err))
	return chatCannedText(chatID, "quiet_failed")
}

// chatQuietAsked answers an addressed "be quiet" of an administrator, judged live. From anybody else it is ordinary
// talk; when the rights cannot be checked, the answer says so and nothing changes.
func chatQuietAsked(b *gotgbot.Bot, msg *gotgbot.Message, userID int64, span time.Duration) bool {
	ctx, cancel := context.WithTimeout(context.Background(), chatWatchTimeout)
	defer cancel()
	role, err := chatLiveMemberRole(ctx, b, msg.Chat.Id, userID)
	switch {
	case err != nil:
		chatPhraseAnswer(b, msg, userID, chatCannedText(msg.Chat.Id, "lockdown_check_failed"))
	case role != chatRoleAdmin && role != chatRoleOwner:
		return false
	default:
		chatPhraseAnswer(b, msg, userID, chatQuietStart(msg.Chat.Id, span))
	}
	return true
}

// chatQuietSpan reads what follows the words: nothing, polite words, and a time written as 6h, "2 hours" or "an hour".
// ok is false when anything else was said, which is talk and no request.
func chatQuietSpan(rest string) (span time.Duration, ok bool) {
	words := strings.FieldsFunc(strings.ToLower(rest), func(r rune) bool { return unicode.IsSpace(r) || unicode.IsPunct(r) })
	words = slices.DeleteFunc(words, func(w string) bool { return slices.Contains(chatPhraseFillers, w) })
	if len(words) == 0 {
		return chatQuietDefault, true
	}
	said := strings.Join(words, " ")
	unit := strings.TrimLeft(said, "0123456789")
	amount := strings.TrimSuffix(said, unit)
	return chatQuietTime(cmp.Or(amount, "1") + chatQuietUnit(strings.TrimSpace(unit)))
}

// chatQuietUnit is the short form of a unit of time, or a sign that no time ends in.
func chatQuietUnit(word string) string {
	for _, u := range chatQuietUnits {
		if slices.Contains(u.short, word) || slices.ContainsFunc(u.prefixes, func(p string) bool {
			return strings.HasPrefix(word, p) && !strings.Contains(word, " ")
		}) {
			return u.unit
		}
	}
	return "?"
}

// chatQuietTime reads a time such as 6h; it is negative when it is out of bounds.
func chatQuietTime(token string) (time.Duration, bool) {
	spec, matched, err := extraction.ParseDurationToken(token)
	if !matched {
		return 0, false
	}
	span := time.Duration(spec.Seconds) * time.Second
	if err != nil || span < chatQuietMin || span > chatQuietMax {
		return -1, true
	}
	return span, true
}
