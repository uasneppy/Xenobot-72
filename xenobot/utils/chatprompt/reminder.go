package chatprompt

// The late persona reminder. The persona and its rules sit at the very start of a long prompt, and a
// model's attention to them fades by the time it reaches the message it answers, so a short code-owned
// reminder of the voice repeats them close to the end of the user text. It names no one, holds no member
// text and is the same bytes for every chat of a language: English, like ReplyNote, because it speaks to
// the model and not to the group.

const (
	personaReminderVoice = "Stay Xenobot-72: a deadpan facility announcer, short declarative sentences, dry verdicts, " +
		"and calm warmth, not jokes, when someone is hurting."
	personaReminderReply = " Keep replies short by default: one to four sentences unless the question needs more. " +
		"Think silently; only the message between " + ReplyOpen + " and " + ReplyClose + " is kept."
	personaReminderChime = " Keep the line short: one or two sentences."
)

// PersonaReminder is the reminder a conversation reply's user text carries just before ReplyNote: the
// voice, short replies by default and no reasoning outside the reply tags. The language code is accepted
// so a later version can vary it; today every code gets the same text.
func PersonaReminder(code string) string {
	_ = code
	return personaReminderVoice + personaReminderReply
}

// PersonaReminderChime is the chime-in's reminder, the last thing in its user text: the voice and the
// length of a line only. A chime-in answers JSON, so it never mentions the reply tags.
func PersonaReminderChime(code string) string {
	_ = code
	return personaReminderVoice + personaReminderChime
}
