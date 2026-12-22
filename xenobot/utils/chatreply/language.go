package chatreply

import (
	"regexp"
	"unicode"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

// The conversation's language check (Phase 38). The test is the share of Cyrillic against Latin letters. It
// only knows two scripts, so it judges a language whose script is one of them (Ukrainian and Russian are
// Cyrillic; English, Spanish, French, Portuguese and Indonesian are Latin) and says nothing about any other
// (Hindi). It can not tell Ukrainian from Russian: that is a stated limit.

const languageMinLetters = 12

// Script is the writing system a language is expected in.
type Script int

const (
	// ScriptUnknown is a language this check does not judge.
	ScriptUnknown Script = iota
	// ScriptCyrillic is Ukrainian and Russian.
	ScriptCyrillic
	// ScriptLatin is English, Spanish, French, Portuguese and Indonesian.
	ScriptLatin
)

// ExpectedScript is the script a reply in the group's language is written in.
func ExpectedScript(code string) Script {
	switch code {
	case "uk", "ru":
		return ScriptCyrillic
	case "en", "es", "fr", "pt", "id":
		return ScriptLatin
	}
	return ScriptUnknown
}

// scriptLetters counts the Cyrillic and Latin letters of a text.
func scriptLetters(text string) (cyrillic, latin int) {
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

// ScriptMismatch reports whether a text is mostly in the other of the two scripts than the group's
// language uses. A text with fewer than 12 letters of either script is never a mismatch ("OK", a name, a
// number), and neither is any language whose script this does not judge.
func ScriptMismatch(code, text string) bool {
	want := ExpectedScript(code)
	if want == ScriptUnknown {
		return false
	}
	cyrillic, latin := scriptLetters(text)
	if cyrillic+latin < languageMinLetters {
		return false
	}
	if want == ScriptCyrillic {
		return latin > cyrillic
	}
	return cyrillic > latin
}

// languageRequestPattern finds a member asking for a language or a translation by name. It is
// deliberately wide: when it matches, no retry is made and the reply stands as the model wrote it.
var languageRequestPattern = regexp.MustCompile(`(?i)(англ|english|росій|русск|рос(і|и)йськ|russian|польськ|polish|німецьк|german|deutsch|french|франц|spanish|español|іспанськ|по-\p{L}+|переклад|перекл[ао]ди|translate|\b(answer|reply|respond|speak|write) in\b|відповід\p{L}*\s+(\p{L}+ськ|на\b)|мовою)`)

// ExplicitLanguageRequest reports whether the member's message may ask for another language.
func ExplicitLanguageRequest(message string) bool {
	return languageRequestPattern.MatchString(message)
}

// DropForeignBotTurns removes the bot's own earlier replies that are clearly in the other script from a
// transcript, so an old English reply never teaches the next one to answer in English. The members' lines
// are all kept. Nothing is removed for a language this does not judge. ids is a parallel slice of message
// IDs (nil for none): the IDs of the turns that are kept come back in the same order.
func DropForeignBotTurns(turns []chatprompt.Turn, ids []int64, code string) ([]chatprompt.Turn, []int64) {
	if ExpectedScript(code) == ScriptUnknown {
		return turns, ids
	}
	kept := turns[:0:0]
	var keptIDs []int64
	for i, turn := range turns {
		if turn.Bot && ScriptMismatch(code, turn.Text) {
			continue
		}
		kept = append(kept, turn)
		if ids != nil {
			keptIDs = append(keptIDs, ids[i])
		}
	}
	return kept, keptIDs
}
