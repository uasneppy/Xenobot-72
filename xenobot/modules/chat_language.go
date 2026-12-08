package modules

import (
	"regexp"
	"unicode"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

// The conversation's language guard (Phase 38). The group's language setting picks the persona text
// and states the reply language as an instruction; this file holds the two cheap checks around it,
// which cost no provider call unless the model got the language wrong: a script test of a reply, and
// the removal of the bot's own old replies in another language from the transcript.
//
// The test is the share of Cyrillic against Latin letters. It only knows two scripts, so it judges a
// language whose script is one of them (Ukrainian and Russian are Cyrillic; English, Spanish, French,
// Portuguese and Indonesian are Latin) and says nothing about any other (Hindi). It can not tell
// Ukrainian from Russian: that is a stated limit.

const chatLanguageMinLetters = 12

// chatLanguageGuard switches the retry and the transcript filter. It is on in production and only a
// variable so the many tests whose scripted replies are English in a Ukrainian-language group (the
// default) can say what they are about; the guard's own tests turn it on.
var chatLanguageGuard = true

type chatScript int

const (
	chatScriptUnknown chatScript = iota
	chatScriptCyrillic
	chatScriptLatin
)

// chatExpectedScript is the script a reply in the group's language is written in.
func chatExpectedScript(code string) chatScript {
	switch code {
	case "uk", "ru":
		return chatScriptCyrillic
	case "en", "es", "fr", "pt", "id":
		return chatScriptLatin
	}
	return chatScriptUnknown
}

// chatScriptLetters counts the Cyrillic and Latin letters of a text.
func chatScriptLetters(text string) (cyrillic, latin int) {
	for _, r := range text {
		switch {
		case unicode.Is(unicode.Cyrillic, r):
			cyrillic++
		case unicode.Is(unicode.Latin, r):
			latin++
		}
	}
	return cyrillic, latin
}

// chatScriptMismatch reports whether a text is mostly in the other of the two scripts than the group's
// language uses. A text with fewer than chatLanguageMinLetters letters of either script is never a
// mismatch ("OK", a name, a number), and neither is any language whose script this does not judge.
func chatScriptMismatch(code, text string) bool {
	want := chatExpectedScript(code)
	if want == chatScriptUnknown {
		return false
	}
	cyrillic, latin := chatScriptLetters(text)
	if cyrillic+latin < chatLanguageMinLetters {
		return false
	}
	if want == chatScriptCyrillic {
		return latin > cyrillic
	}
	return cyrillic > latin
}

// chatLanguageRequestPattern finds a member asking for a language or a translation by name. It is
// deliberately wide: when it matches, no retry is made and the reply stands as the model wrote it.
var chatLanguageRequestPattern = regexp.MustCompile(`(?i)(англ|english|росій|русск|рос(і|и)йськ|russian|польськ|polish|німецьк|german|deutsch|french|франц|spanish|español|іспанськ|по-\p{L}+|переклад|перекл[ао]ди|translate|\b(answer|reply|respond|speak|write) in\b|відповід\p{L}*\s+(\p{L}+ськ|на\b)|мовою)`)

// chatExplicitLanguageRequest reports whether the member's message may ask for another language.
func chatExplicitLanguageRequest(message string) bool {
	return chatLanguageRequestPattern.MatchString(message)
}

// chatDropForeignBotTurns removes the bot's own earlier replies that are clearly in the other script
// from a transcript, so an old English reply never teaches the next one to answer in English. The
// members' lines are all kept. Nothing is removed for a language this does not judge.
func chatDropForeignBotTurns(turns []chatprompt.Turn, code string) []chatprompt.Turn {
	kept, _ := chatDropForeignBotTurnsWithIDs(turns, nil, code)
	return kept
}

// chatDropForeignBotTurnsWithIDs is chatDropForeignBotTurns for turns with a parallel slice of message IDs
// (nil for none): the IDs of the turns it keeps are returned in the same order.
func chatDropForeignBotTurnsWithIDs(turns []chatprompt.Turn, ids []int64, code string) ([]chatprompt.Turn, []int64) {
	if !chatLanguageGuard || chatExpectedScript(code) == chatScriptUnknown {
		return turns, ids
	}
	kept := turns[:0:0]
	var keptIDs []int64
	for i, turn := range turns {
		if turn.Bot && chatScriptMismatch(code, turn.Text) {
			continue
		}
		kept = append(kept, turn)
		if ids != nil {
			keptIDs = append(keptIDs, ids[i])
		}
	}
	return kept, keptIDs
}

// chatLanguageRetryNote is the stronger instruction a retry ends with.
func chatLanguageRetryNote(language string) string {
	return "Your previous draft was not written in " + chatprompt.Clean(language, 60) +
		". Write the reply again entirely in " + chatprompt.Clean(language, 60) +
		"; keep only names and terms that stay as they are in their original script. " + chatprompt.ReplyNote
}

// chatWithLanguageRetry returns the request with the stronger language instruction as its last text,
// in the media-free prompt too.
func chatWithLanguageRetry(req chatRequest, language string) chatRequest {
	note := "\n\n" + chatLanguageRetryNote(language)
	req.User += note
	if req.UserNoMedia != "" {
		req.UserNoMedia += note
	}
	return req
}
