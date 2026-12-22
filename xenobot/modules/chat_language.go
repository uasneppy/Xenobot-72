package modules

import (
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatreply"
)

// The conversation's language guard (Phase 38). The group's language setting picks the persona text
// and states the reply language as an instruction; around it sit two cheap checks, which cost no
// provider call unless the model got the language wrong: a script test of a reply, and the removal of
// the bot's own old replies in another language from the transcript. Both tests are pure and live in
// xenobot/utils/chatreply.

// chatLanguageGuard switches the retry and the transcript filter. It is on in production and only a
// variable so the many tests whose scripted replies are English in a Ukrainian-language group (the
// default) can say what they are about; the guard's own tests turn it on.
var chatLanguageGuard = true

func chatScriptMismatch(code, text string) bool { return chatreply.ScriptMismatch(code, text) }

func chatExplicitLanguageRequest(message string) bool {
	return chatreply.ExplicitLanguageRequest(message)
}

// chatDropForeignBotTurns is chatDropForeignBotTurnsWithIDs without message IDs.
func chatDropForeignBotTurns(turns []chatprompt.Turn, code string) []chatprompt.Turn {
	kept, _ := chatDropForeignBotTurnsWithIDs(turns, nil, code)
	return kept
}

// chatDropForeignBotTurnsWithIDs removes the bot's own earlier replies in the other script (see
// chatreply.DropForeignBotTurns) while the guard is on.
func chatDropForeignBotTurnsWithIDs(turns []chatprompt.Turn, ids []int64, code string) ([]chatprompt.Turn, []int64) {
	if !chatLanguageGuard {
		return turns, ids
	}
	return chatreply.DropForeignBotTurns(turns, ids, code)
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
