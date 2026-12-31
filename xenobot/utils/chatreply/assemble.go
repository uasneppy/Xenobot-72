package chatreply

import (
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

// Conversation is everything a conversation request is built from, once it is known. Nothing in it is read
// from anywhere: the bot fills it from its stores, scripts/aieval from a test case. No user ID, username or
// chat ID belongs in it.
type Conversation struct {
	// Code is the group's language code and Language that language's own name.
	Code, Language string
	// Date is today's date in the group's zone, already formatted.
	Date        string
	BotUsername string
	Title       string
	// Tone, Card and Style are the group's voice (see chatprompt.Chat).
	Tone        int
	Card, Style string
	Trust       chatprompt.SpeakerTrust

	// Days, Summary, Lore and LorebookAlways are the cacheable background.
	Days           chatprompt.DaysView
	Summary        string
	Lore           []string
	LorebookAlways []chatprompt.LorebookItem
	// Rules are the group's own rules as the bot stores them, cacheable like the lore. Only a conversation
	// reply carries them (see chatprompt.RulesSection).
	Rules string

	// The sections of the user turn. Now is the present time in the group's zone; zero leaves it out.
	Now             time.Time
	MemoryNotes     []string
	TodayNotes      []string
	OlderDays       []chatprompt.DayMemory
	RecallChunks    []chatprompt.Recalled
	KnowledgeChunks []string
	LorebookHits    []chatprompt.LorebookItem
	// History is the conversation before Message, oldest first (see chatprompt.ConversationLines).
	History     []chatprompt.Turn
	Quoted      *chatprompt.Turn
	Message     chatprompt.Turn
	Files       []chatprompt.File
	ActiveFloor bool

	// MediaNotes describe the attachments sent with the request. HasMedia says there are some, and then
	// NoMediaNotes are the notes of the same turn sent again without them.
	MediaNotes   []string
	HasMedia     bool
	NoMediaNotes []string
}

// Prompt is the strings of a conversation request. UserNoMedia is empty without media.
type Prompt struct {
	Static, Dynamic, Background, User, UserNoMedia string
}

// Assemble builds the request: the static text is the same bytes for every chat of a language; the dynamic
// text holds the group's title, language, date and voice; the background holds what rarely changes; the
// user text holds the turn's sections and ends with the late reminders.
func Assemble(c Conversation) Prompt {
	replyLanguage := chatprompt.ReplyLanguageName(c.Code, c.Language)
	user := func(notes []string) string {
		inner := chatprompt.UserWithMemory(c.MemoryNotes, chatprompt.UserWithMediaReminder(c.History, c.Quoted, c.Message, c.Files, notes, chatprompt.PersonaReminder(c.Code)))
		days := chatprompt.TodayNotesSection(c.TodayNotes) + chatprompt.OlderDaysSection(c.Now, c.OlderDays)
		text := chatprompt.ClockLine(c.Now) + days + chatprompt.UserWithRecall(c.RecallChunks, c.Now, chatprompt.UserWithKnowledge(c.KnowledgeChunks, chatprompt.UserWithLorebook(c.LorebookHits, inner)))
		if c.ActiveFloor {
			text += "\n\n" + chatprompt.ActiveFloorNote
		}
		if reminder := chatprompt.ReplyLanguageReminder(replyLanguage); reminder != "" {
			text += "\n\n" + reminder
		}
		return text
	}
	p := Prompt{
		Static: chatprompt.StaticFor(c.Code),
		Dynamic: chatprompt.Dynamic(chatprompt.Chat{
			Title: c.Title, Language: c.Language, Date: c.Date, BotUsername: c.BotUsername,
			Tone: c.Tone, Card: c.Card, Style: c.Style, ReplyLanguage: replyLanguage,
			SpeakerTrust: c.Trust,
		}),
		User:       user(c.MediaNotes),
		Background: Background(c.Days, c.Summary, c.Lore, c.LorebookAlways) + chatprompt.RulesSection(c.Rules),
	}
	if c.HasMedia {
		p.UserNoMedia = user(c.NoMediaNotes)
	}
	return p
}

// Background builds the cacheable user Background in fixed order: the past days, topic rolling
// summary, group lore, then always-on lorebook entries.
func Background(days chatprompt.DaysView, summary string, lore []string, always []chatprompt.LorebookItem) string {
	return chatprompt.DaysSection(days) + chatprompt.SummarySection(summary) + chatprompt.LoreSection(lore) + chatprompt.LorebookSection(always)
}
