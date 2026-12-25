package modules

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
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
		"por", "favor", "un", "poco", "durante", "ahora", "sil", "te", "plaît", "peu", "pendant", "um", "pouco", "agora",
		"tolong", "dulu", "sebentar", "selama", "कृपया", "थोड़ा", "अभी",
	}
	// chatQuietUnits are the units of time by every form they are written in. Only whole words count: many names begin
	// like one ("be quiet, James" is no hour).
	chatQuietUnits = []struct {
		length time.Duration
		words  []string
	}{
		{7 * 24 * time.Hour, []string{
			"w", "тиж", "тиждень", "тижня", "тижні", "тижнів", "нед", "неделя", "неделю", "недели", "недель",
			"недельку", "week", "weeks", "semana", "semanas", "semaine", "semaines", "minggu", "हफ़्ता", "हफ़्ते",
			"हफ़्तों", "हफ्ता", "हफ्ते", "हफ्तों",
		}},
		{24 * time.Hour, []string{
			"d", "д", "j", "дн", "день", "дня", "дні", "днів", "дней", "денёк", "деньок", "доба", "добу", "доби", "діб",
			"сутки", "суток", "day", "days", "día", "días", "dia", "dias", "jour", "jours", "journée", "hari", "दिन",
			"दिनों",
		}},
		{time.Hour, []string{
			"h", "г", "ч", "год", "година", "годину", "години", "годин", "годинку", "годинки", "годинок", "час", "часа",
			"часов", "часик", "часика", "часок", "hour", "hours", "hr", "hrs", "hora", "horas", "heure", "heures", "jam", "घंटा",
			"घंटे", "घंटों",
		}},
		{time.Minute, []string{
			"m", "м", "хв", "хвилина", "хвилину", "хвилини", "хвилин", "хвилинку", "хвилинки", "хвилинок",
			"хвилиночку", "мин",
			"минута", "минуту", "минуты", "минут", "минутку", "минутки", "минуток", "минуточку", "min", "mins", "minute",
			"minutes", "minuto", "minutos", "minutito", "minutinho", "menit", "मिनट", "मिनटों",
		}},
	}
	// Times written in words, Ukrainian, Russian and English. chatQuietNumbers are one to nineteen and chatQuietTens
	// twenty, thirty, forty and fifty, in order.
	chatQuietNumbers = [][]string{
		{"один", "одна", "одну", "one"}, {"два", "дві", "две", "two"}, {"три", "three"}, {"чотири", "четыре", "four"},
		{"пять", "five"}, {"шість", "шесть", "six"}, {"сім", "семь", "seven"}, {"вісім", "восемь", "eight"},
		{"девять", "nine"}, {"десять", "ten"}, {"одинадцять", "одиннадцать", "eleven"}, {"дванадцять", "двенадцать", "twelve"},
		{"тринадцять", "тринадцать", "thirteen"}, {"чотирнадцять", "четырнадцать", "fourteen"},
		{"пятнадцять", "пятнадцать", "fifteen"}, {"шістнадцять", "шестнадцать", "sixteen"},
		{"сімнадцять", "семнадцать", "seventeen"}, {"вісімнадцять", "восемнадцать", "eighteen"},
		{"девятнадцять", "девятнадцать", "nineteen"},
	}
	chatQuietTens = [][]string{
		{"двадцять", "двадцать", "twenty"}, {"тридцять", "тридцать", "thirty"}, {"сорок", "forty"},
		{"пятдесят", "пятьдесят", "fifty"},
	}
	chatQuietHalves     = []string{"пів", "пол", "half"}                                     // before a unit, or its first letters
	chatQuietOneAndHalf = []string{"півтори", "півтора", "полтора", "полторы"}               // before a unit
	chatQuietAndHalves  = []string{"з половиною", "із половиною", "с половиной", "and half"} // after a number or a unit
	// chatQuietAbout are the forms of a unit that may stand before its number and make it a guess: "часа два". The
	// form for one does not: "час два" is an hour or two.
	chatQuietAbout = []string{
		"хвилини", "хвилин", "години", "годин", "дні", "днів", "тижні", "тижнів",
		"минуты", "минут", "часа", "часов", "дня", "дней", "недели", "недель",
	}
	chatQuietUntilMorning = []string{
		"до ранку", "до завтра", "до утра", "до завтрашнього ранку", "до завтрашнего утра",
		"until morning", "until the morning", "until tomorrow", "until tomorrow morning",
		"till morning", "till the morning", "till tomorrow", "till tomorrow morning",
	}
)

// chatQuietDecimal finds a half written as a decimal: "1.5" or "1,5".
var chatQuietDecimal = regexp.MustCompile(`(\d)[.,]5(\D|$)`)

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
	defer commandQuiet(c.Bot, c.Chat, actorOfCommand(c.Ctx))()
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

// chatQuietAsked answers a "be quiet" of an administrator, judged live. From anybody else it is ordinary talk. When the
// rights cannot be checked nothing changes: an addressed one is told so, and one nobody addressed to the bot gets no
// answer, neither here nor from a model that would promise something.
func chatQuietAsked(b *gotgbot.Bot, msg *gotgbot.Message, userID int64, phrase chatPhrase) bool {
	ctx, cancel := context.WithTimeout(context.Background(), chatWatchTimeout)
	defer cancel()
	role, err := chatLiveMemberRole(ctx, b, msg.Chat.Id, userID)
	switch {
	case err != nil && phrase.inTalk:
	case err != nil:
		chatPhraseAnswer(b, msg, userID, chatCannedText(msg.Chat.Id, "lockdown_check_failed"))
	case role != chatRoleAdmin && role != chatRoleOwner:
		return false
	default:
		if phrase.morning {
			now := chatQuietNow()
			phrase.span = chatNextMorning(now, chatClock(ctx, msg.Chat.Id)).Sub(now)
		}
		defer commandQuiet(b, &msg.Chat, func() logActor { return logActorOf(nil, msg.From) })()
		answer := chatQuietStart(msg.Chat.Id, phrase.span)
		if chatIsQuiet(msg.Chat.Id) {
			// What the same person said just before is not answered after the promise.
			chatBurstDrop(chatBurstKey{chatTopic{msg.Chat.Id, chatMessageThreadID(msg)}, userID}, false)
		}
		chatPhraseAnswer(b, msg, userID, answer)
	}
	return true
}

// chatQuietMorningHour is when "until morning" ends, in the group's zone.
const chatQuietMorningHour = 8

// chatNextMorning is the next morning that is at least the shortest quiet time away.
func chatNextMorning(now time.Time, zone *time.Location) time.Time {
	local := now.In(zone)
	morning := time.Date(local.Year(), local.Month(), local.Day(), chatQuietMorningHour, 0, 0, 0, zone)
	if morning.Sub(now) < chatQuietMin {
		morning = time.Date(local.Year(), local.Month(), local.Day()+1, chatQuietMorningHour, 0, 0, 0, zone)
	}
	return morning
}

// chatQuietSpan reads what follows the words: nothing, polite words or a nod, "until morning", or a time written as 6h,
// "1.5 hours", "twenty minutes" or "an hour and a half"; the span is negative when it is out of bounds. ok is false
// when anything else was said, which is talk and no request.
func chatQuietSpan(rest string) (span time.Duration, morning, ok bool) {
	rest = strings.Map(func(r rune) rune {
		if strings.ContainsRune(chatApostrophes, r) {
			return -1
		}
		return unicode.ToLower(r)
	}, rest)
	rest = chatQuietDecimal.ReplaceAllString(rest, "$1 "+chatQuietAndHalves[0]+" $2")
	words := strings.FieldsFunc(rest, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r) })
	words = slices.DeleteFunc(words, func(w string) bool {
		// A mark alone is what is left of an emoji.
		return slices.Contains(chatPhraseFillers, w) || slices.Contains(chatPhraseNods, w) || strings.IndexFunc(w, unicode.IsMark) == 0
	})
	said := strings.Join(words, " ")
	switch {
	case said == "":
		return chatQuietDefault, false, true
	case slices.Contains(chatQuietUntilMorning, said):
		return 0, true, true
	}
	halves, unit := chatQuietAmount(said)
	length := chatQuietUnit(unit)
	if length == 0 {
		return 0, false, false
	}
	if span = length / 2 * time.Duration(halves); span < chatQuietMin || span > chatQuietMax {
		span = -1
	}
	return span, false, true
}

// chatQuietAmount splits a time into how many halves of its unit it is and the unit.
func chatQuietAmount(said string) (halves int, unit string) {
	extra := 0
	for _, half := range chatQuietAndHalves {
		if before, after, found := strings.Cut(" "+said+" ", " "+half+" "); found {
			said, extra = strings.TrimSpace(before+" "+after), 1
			break
		}
	}
	first, following, _ := strings.Cut(said, " ")
	if following != "" && slices.Contains(chatQuietAbout, first) {
		said = following + " " + first
		first, following, _ = strings.Cut(said, " ")
	}
	if extra == 0 {
		if slices.Contains(chatQuietOneAndHalf, first) {
			return 3, following
		}
		for _, half := range chatQuietHalves {
			if unit, ok := strings.CutPrefix(said, half); ok {
				return 1, strings.TrimSpace(unit)
			}
		}
	}
	if n, rest := chatQuietNumber(said); n > 0 {
		return 2*n + extra, rest
	}
	unit = strings.TrimLeft(said, "0123456789")
	if unit == said {
		return 2 + extra, unit
	}
	// Any number past the longest quiet time in minutes is too much in every unit.
	n, _ := strconv.Atoi(strings.TrimSuffix(said, unit))
	return 2*min(n, int(chatQuietMax/time.Minute)+1) + extra, strings.TrimSpace(unit)
}

// chatQuietNumber reads a number written in words at the start of a time, 0 for none, and returns what follows it.
func chatQuietNumber(said string) (n int, following string) {
	place := func(numbers [][]string, word string) int {
		return slices.IndexFunc(numbers, func(names []string) bool { return slices.Contains(names, word) }) + 1
	}
	first, following, _ := strings.Cut(said, " ")
	tens := place(chatQuietTens, first)
	if tens == 0 {
		return place(chatQuietNumbers, first), following
	}
	next, after, _ := strings.Cut(following, " ")
	if ones := place(chatQuietNumbers[:9], next); ones > 0 {
		return 10*(tens+1) + ones, after
	}
	return 10 * (tens + 1), following
}

// chatQuietUnit is the length of a unit of time, 0 for a word that is none.
func chatQuietUnit(word string) time.Duration {
	for _, u := range chatQuietUnits {
		if slices.Contains(u.words, word) {
			return u.length
		}
	}
	return 0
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
