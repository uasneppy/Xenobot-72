package modules

import (
	"github.com/uasneppy/Xenobot-72/xenobot/db/presence"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatreply"
)

func chatRepeatsItself(reply string, recent []string) (string, bool) {
	return chatreply.RepeatsItself(reply, recent)
}

// chatStyleRetry is the one extra instruction the reply's style retry appends to the request.
type chatStyleRetry struct {
	Note string
	// Reason is a fixed class for the log ("repetition" or "avoided"), never the phrase.
	Reason string
}

// chatStyleRetryOf is the one place that decides the style retry: the repetition note when text repeats
// one of the recent bot turns, else the avoid note when a retry phrase of the group's list matches, else nothing.
func chatStyleRetryOf(text string, recent []string, avoided []presence.AvoidPhrase) (chatStyleRetry, bool) {
	if opening, repeated := chatRepeatsItself(text, recent); repeated {
		return chatStyleRetry{Note: chatprompt.RepetitionNote(opening), Reason: "repetition"}, true
	}
	if p, ok := chatMatchAvoided(text, chatAvoidOnly(avoided, presence.AvoidRetry)); ok {
		return chatStyleRetry{Note: chatprompt.AvoidNote(p.Phrase), Reason: "avoided"}, true
	}
	return chatStyleRetry{}, false
}
