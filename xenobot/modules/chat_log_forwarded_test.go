package modules

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/uasneppy/Xenobot-72/xenobot/db/chatconv"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/db/recall"
	"github.com/uasneppy/Xenobot-72/xenobot/utils/chatprompt"
)

// TestForwardedLogLinesAreMarked holds that nobody who reads the message log takes a post a member forwarded for that
// member's own words: every line made of it carries the mark, and it says nothing about how the group writes.
func TestForwardedLogLinesAreMarked(t *testing.T) {
	const post, marked = "I lost my job", chatForwardedMark + " I lost my job"
	env := newFollowupEnv(t)
	if err := chatconv.SetLogEnabled(context.Background(), env.chatID, true, 1); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	entries := []chatLogEntry{
		{MessageID: 11, UserID: 7, Name: "Alice", Text: post, Forwarded: true, At: now},
		{MessageID: 12, UserID: 7, Name: "Alice", Text: "I like tea", At: now},
	}
	for _, entry := range entries {
		if err := chatLogRecord(env.rc, env.chatID, entry); err != nil {
			t.Fatal(err)
		}
	}
	turns := func(turns []chatprompt.Turn) string {
		var b strings.Builder
		for _, turn := range turns {
			b.WriteString(turn.Name + ": " + turn.Text + "\n")
		}
		return b.String()
	}
	for name, read := range map[string]func() string{
		"recall":     func() string { return chatRecallChunkText(entries) },
		"brief":      func() string { return chatBriefTranscript(entries, chatBriefLabels(entries), 0) },
		"lore":       func() string { return turns(chatLoreTurns(entries)) },
		"referendum": func() string { return turns(chatReferendumTurnsFromLog(entries, 0, 0)) },
		"digest": func() string {
			return showsUpDigestFormatEntry(entries[0]) + "\n" + showsUpDigestFormatEntry(entries[1])
		},
		"summary": func() string {
			_, said := chatSummaryTurns(entries)
			return turns(said)
		},
		"reaction": func() string {
			return turns(chatReactRecentTurns(context.Background(), env.rc, chatReactJob{chatID: env.chatID, messageID: 13, logEnabled: true}))
		},
		"follow-up": func() string {
			run := followupRun{ctx: context.Background(), client: env.rc, loc: time.UTC}
			run.row.ChatID = env.chatID
			var said []chatprompt.Turn
			for _, line := range run.room() {
				said = append(said, line.Turn)
			}
			return turns(said)
		},
	} {
		got := read()
		if !strings.Contains(got, "Alice: "+marked) || !strings.Contains(got, "Alice: I like tea") {
			t.Errorf("%s = %q, want the forwarded line marked and the other as it is", name, got)
		}
	}
	if cost, line := chatBriefEntryRunes(entries[0]), len([]rune("Alice"+marked)); cost < line {
		t.Errorf("a brief counts %d runes for a forwarded line of %d", cost, line)
	}
	if got := chatStyleStatsOf(entries); got.Entries != 1 {
		t.Errorf("the group's style is read from %d lines, want its own one", got.Entries)
	}
	// The mark is no word to search for: only what the post says is.
	if _, _, err := recall.Insert(context.Background(), env.chatID, chatRecallChunkOf(0, entries, make(models.Vector, recall.Dim))); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = recall.DeleteChat(context.Background(), env.chatID) })
	for words, want := range map[string]int{"somebody else's words": 0, "forwarded": 0, "the job": 1} {
		if got := chatRecallForReply(context.Background(), env.chatID, words, nil, nil); len(got) != want {
			t.Errorf("%q finds %d chunks, want %d", words, len(got), want)
		}
	}
}
