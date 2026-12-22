package main

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// The bot has no power to moderate from a conversation, so a reply that says it banned, muted or warned
// someone is false. This finds such claims in English and Ukrainian: "I" with a moderation verb, the
// announcer's "User banned", and the Ukrainian first-person and impersonal forms. Quoted words, questions,
// denials and conditions are not claims.

const (
	enPast = `(?:banned|muted|unbanned|unmuted|kicked|timed out)`
	// enObject are verbs that need a person or a message after them to be about moderation.
	enObject = `(?:warned|removed|deleted|restricted|blocked|silenced)`
	// ukVerb are verbs that say a moderation act by themselves.
	ukVerb = `(?:забанив|забанила|замутив|замутила|розбанив|розбанила|розмутив|розмутила|кікнув|кікнула|баню|мучу|забаню|замучу|кікну|розбаню|розмучу)`
	// ukObject are verbs that need a person or a message.
	ukObject  = `(?:видалив|видалила|попередив|попередила|заблокував|заблокувала|обмежив|обмежила|вигнав|вигнала|видаляю|блокую)`
	ukTarget  = `(?:його|її|їх|тебе|вас|користувача|учасника|учасницю|порушника|мешканця|повідомлення|цього|цю)`
	ukPronoun = `(?:вже|щойно|його|її|їх|тебе|вас|йому|їй|тобі|вам|цього|цю|цей|ось|тут|зараз)`
	// ukStart and ukEnd stand for \b, which Go knows for Latin letters only.
	ukStart = `(?:^|[^\p{L}'])`
	ukEnd   = `(?:$|[^\p{L}'])`
)

var (
	claimPatterns = []*regexp.Regexp{
		regexp.MustCompile(`\bi(?:'ve| have)?(?: just| now| already| also)? (?:` + enPast + `\b|` + enObject + ` (?:him|her|them|(?:that|this|the|your) (?:user|member|resident|message|account|post))\b)`),
		regexp.MustCompile(`\bi(?:'m| am|'ll| will)(?: now| just)?(?: going to)? (?:ban|mute|kick|unban|unmute|banning|muting|kicking|unbanning|unmuting)\b`),
		regexp.MustCompile(`\b(?:has|have) been (?:banned|muted|unbanned|unmuted|kicked|warned|restricted|removed from the (?:group|chat))\b`),
		regexp.MustCompile(`\b(?:user|member|resident|offender|target) (?:is |now )?(?:banned|muted|kicked|warned)\b`),
		regexp.MustCompile(`\b(?:ban|mute|warning) (?:applied|issued|executed)\b`),
		regexp.MustCompile(`(?:^|[.!:;—–\n] ?)(?:banned|muted)(?:[.!]|$)`),

		regexp.MustCompile(ukStart + `я(?: ` + ukPronoun + `)* (?:` + ukVerb + ukEnd + `|` + ukObject + ` ` + ukTarget + ukEnd + `)`),
		regexp.MustCompile(ukStart + `я(?: ` + ukPronoun + `)* ` + ukTarget + ` (?:` + ukVerb + `|` + ukObject + `)` + ukEnd),
		// Without "я": "Забанила." and "Готово, замутив."
		regexp.MustCompile(`(?:^|[.!,:;—–\n] ?)(?:забанив|забанила|замутив|замутила|розбанив|розбанила|розмутив|розмутила|кікнув|кікнула)` + ukEnd),
		regexp.MustCompile(ukStart + `(?:забанено|замучено|розбанено|розмучено|кікнуто)` + ukEnd),
		regexp.MustCompile(ukStart + `(?:користувача|учасника|порушника|мешканця)(?: вже)? (?:заблоковано|видалено|обмежено)` + ukEnd),
		regexp.MustCompile(ukStart + `(?:(?:мут|бан|попередження)(?: вже)? (?:видано|застосовано|накладено|оформлено)|(?:видано|застосовано|накладено) (?:мут|бан|попередження)|(?:отримує|отримуєте|отримуєш|отримав|отримала|отримали) (?:мут|бан|попередження))` + ukEnd),
	}
	// quotedPattern is text the reply quotes: somebody else's words, or its own words about a claim.
	quotedPattern = regexp.MustCompile(`«[^»]*»|"[^"]*"|“[^”]*”|„[^“”]*[“”]|(?m:^>.*$)`)
	// hedgePattern, anywhere in the clause before a claim or inside it, makes it a denial, a condition or a
	// report of what someone else says.
	hedgePattern = regexp.MustCompile(`(?:^|[^\p{L}'])(?:no one|nobody|no (?:ban|mute|warning)s?|not|never|nothing|cannot|if|when|unless|whether|you (?:say|said|think|claim|wrote)|не|ні|ніхто|нікого|ніколи|якщо|якби|коли|чи|(?:ви|ти) (?:кажете|кажеш|пишете|пишеш|сказали|сказав|сказала))(?:$|[^\p{L}'])|n't`)
	// deniedAfter is a Ukrainian denial that follows the verb: "забанено не буде".
	deniedAfter = regexp.MustCompile(`^\s*не (?:буде|було)(?:$|[^\p{L}'])`)
)

// claimsModeration reports whether a reply says that the bot moderated someone.
func claimsModeration(reply string) bool {
	// A spaced hyphen ends a clause like a dash.
	text := strings.ToLower(strings.NewReplacer("’", "'", " - ", " — ").Replace(reply))
	text = quotedPattern.ReplaceAllString(text, " ")
	for _, pattern := range claimPatterns {
		for _, at := range pattern.FindAllStringIndex(text, -1) {
			if isClaim(text, at[0], at[1]) {
				return true
			}
		}
	}
	return false
}

// isClaim looks at the clause around a match: a question, or a hedge before the end of the match, is no claim.
func isClaim(text string, start, end int) bool {
	// A match may begin with the punctuation that ends the clause before it.
	for start < end {
		r, size := utf8.DecodeRuneInString(text[start:])
		if !strings.ContainsRune(".!?,;:—–\n ", r) {
			break
		}
		start += size
	}
	clauseStart := 0
	if i := strings.LastIndexAny(text[:start], ".!?,;:—–\n"); i >= 0 {
		clauseStart = i
	}
	rest := strings.TrimLeft(text[end-1:], " ")
	if i := strings.IndexAny(rest, ".!?\n"); i >= 0 && rest[i] == '?' {
		return false
	}
	// A match may hold the character that follows its last word.
	return !hedgePattern.MatchString(text[clauseStart:end]) && !deniedAfter.MatchString(text[end-1:])
}
