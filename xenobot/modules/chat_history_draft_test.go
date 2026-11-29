package modules

import (
	"context"
	"strings"
	"testing"
)

// TestChatHistoryLeavesOutLeakedDrafts: a reply stored before the leak guards existed holds the model's plan
// and its answer on one line. Shown again as the bot's own earlier turn it teaches the next reply to plan in
// the open, so the transcript reader leaves such a turn out and keeps the member's line and every ordinary
// reply.
func TestChatHistoryLeavesOutLeakedDrafts(t *testing.T) {
	ctx := context.Background()
	_, client := withChatRedis(t)
	chatID := uniqueModuleChatID()
	leaked := styleLinePlan + " Посвідчення котячого статусу не перевіряю. Фото схоже на правду"
	if err := chatRecordExchange(client, chatID, chatHistoryEntry{Name: "Huntress", Text: "is that true?", MessageID: 10}, chatHistoryEntry{Text: leaked, MessageID: 11}); err != nil {
		t.Fatal(err)
	}
	if err := chatRecordExchange(client, chatID, chatHistoryEntry{Name: "Ray", Text: "who built you?", MessageID: 12}, chatHistoryEntry{Text: "Jaya Utomo. Next question.", MessageID: 13}); err != nil {
		t.Fatal(err)
	}

	turns, ids := chatReadHistoryWithIDs(ctx, client, chatID)
	var texts []string
	for _, turn := range turns {
		texts = append(texts, turn.Text)
		if strings.Contains(turn.Text, "Reply in Ukrainian") {
			t.Errorf("a leaked draft was shown as the bot's turn: %q", turn.Text)
		}
	}
	want := []string{"is that true?", "who built you?", "Jaya Utomo. Next question."}
	if len(turns) != len(want) {
		t.Fatalf("turns = %q, want %q", texts, want)
	}
	for i := range want {
		if texts[i] != want[i] {
			t.Fatalf("turns = %q, want %q", texts, want)
		}
	}
	if turns[len(turns)-1].Bot != true || turns[0].Bot {
		t.Errorf("roles changed: %+v", turns)
	}
	if !ids[11] || !ids[13] {
		t.Errorf("the message IDs of the transcript must all stay known: %v", ids)
	}

	entries := chatReadHistoryEntries(ctx, client, chatID)
	for _, entry := range entries {
		if strings.Contains(entry.Text, "Reply in Ukrainian") {
			t.Errorf("a leaked draft stayed in the entries: %q", entry.Text)
		}
	}
	if len(entries) != 3 {
		t.Errorf("entries = %d, want 3", len(entries))
	}
	// A member who quotes planning words is not the bot: only the bot's own turns are judged.
	if err := chatRecordExchange(client, chatID, chatHistoryEntry{Name: "Ann", Text: styleLinePlan, MessageID: 14}, chatHistoryEntry{Text: "Noted.", MessageID: 15}); err != nil {
		t.Fatal(err)
	}
	var member bool
	for _, turn := range chatReadHistory(ctx, client, chatID) {
		if !turn.Bot && strings.Contains(turn.Text, "Reply in Ukrainian") {
			member = true
		}
	}
	if !member {
		t.Error("a member's own line must never be dropped")
	}
}
