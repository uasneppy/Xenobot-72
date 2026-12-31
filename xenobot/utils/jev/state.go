package jev

import (
	"html"
	"regexp"
	"strings"
)

const (
	// How much of the group's texts is sent, in characters. Chosen by the author, not measured.
	MaxTitleRunes       = 200
	MaxDescriptionRunes = 500
	MaxRulesRunes       = 1500
	// MaxRepliedRunes is how much of the message replied to is sent.
	MaxRepliedRunes = 500
	// MaxExampleRunes is how much of one example is sent.
	MaxExampleRunes = 300

	// LanguageEnglish is the language answer that takes the lower bar.
	LanguageEnglish = "english"
	// The delete probability a verdict must reach. Jev is English-first, so only a message it reads as
	// English is deleted at the lower bar.
	BarEnglish = 0.80
	BarOther   = 0.90
)

// DeleteBar is the probability from which the bot deletes a message the model read as being in language, its
// own answer. The message's language decides and not the group's: an English group still receives posts in
// others. An answer it does not know takes the higher bar.
func DeleteBar(language string) float64 {
	if language == LanguageEnglish {
		return BarEnglish
	}
	return BarOther
}

// Facts is what is known of a message, its sender and its group, in plain values and not yet cut to size.
type Facts struct {
	// Title and Description are the group's, Rules its rules as the bot stores them (HTML), Language its
	// language code.
	Title, Description, Rules, Language string

	FirstSeenDaysAgo, MessagesLastHour, WarnCount int

	Text string
	// RepliedTo is the text or caption of the message this one replies to in the same chat, "" for none.
	RepliedTo string
	// Examples are the group admins' earlier decisions.
	Examples []Example
	// QuotedExternal is what the message quotes from another chat.
	QuotedExternal string
	// LinkDomains are the domains (LinkDomains) of every link of the message, one behind a word or a button
	// included.
	LinkDomains                             []string
	IsForward, IsReply, HasDisguisedLetters bool
	// RecentFromSender is what the sender wrote before, oldest first.
	RecentFromSender []string
	// AskAbuse is State.AskAbuse.
	AskAbuse bool
}

// StateOf is what the model is sent of a message. The bot and scripts/aieval both build their requests here.
func StateOf(f Facts) State {
	return State{
		Chat: ChatState{
			Title:       Truncate(f.Title, MaxTitleRunes),
			Description: Truncate(f.Description, MaxDescriptionRunes),
			Rules:       Truncate(plainText(f.Rules), MaxRulesRunes),
			Language:    f.Language,
			Examples:    cutExamples(f.Examples),
		},
		Sender: SenderState{
			FirstSeenDaysAgo: f.FirstSeenDaysAgo,
			MessagesLastHour: f.MessagesLastHour,
			WarnCount:        f.WarnCount,
		},
		Message: MessageState{
			Text:           MessageText(f.Text),
			RepliedTo:      Truncate(f.RepliedTo, MaxRepliedRunes),
			QuotedExternal: Truncate(f.QuotedExternal, MaxMessageRunes),
			HasLink:        len(f.LinkDomains) > 0,
			LinkDomains:    f.LinkDomains,
			IsForward:      f.IsForward,
			IsReply:        f.IsReply,

			HasDisguisedLetters: f.HasDisguisedLetters,
		},
		RecentFromSender: f.RecentFromSender,
		AskAbuse:         f.AskAbuse,
	}
}

// cutExamples cuts each example to size and leaves out an empty one.
func cutExamples(examples []Example) []Example {
	var out []Example
	for _, example := range examples {
		if example.Text = Truncate(example.Text, MaxExampleRunes); example.Text != "" {
			out = append(out, example)
		}
	}
	return out
}

var (
	tagPattern = regexp.MustCompile(`<[^>]*>`)
	spaceRun   = regexp.MustCompile(`\s+`)
)

// plainText drops the HTML the bot stores rules in: tags are material irrelevant to the question, and Jev
// loses accuracy as state fills with them.
func plainText(s string) string {
	if s == "" {
		return ""
	}
	return strings.TrimSpace(spaceRun.ReplaceAllString(html.UnescapeString(tagPattern.ReplaceAllString(s, " ")), " "))
}
